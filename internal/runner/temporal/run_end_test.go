package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

func check(t *testing.T, run *model.Run, tell error) (over, failed bool, ended []bson.ObjectID, err error) {
	now := time.Now()
	run.ID, run.TenantID, run.UpdatedAt, run.CreatedAt = bson.NewObjectID(), "t", now, now
	if run.LastBeatAt == nil {
		run.LastBeatAt = &now
	}
	runs := servingRun(t, run)
	runs.EXPECT().FailLive(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(context.Context, string, bson.ObjectID, string, time.Time) { failed = true }).Return(true, nil).Maybe()
	runs.EXPECT().ReconcileHostedStop(mock.Anything, mock.Anything).Return(nil, nil).Maybe() // nobody stops it
	runs.EXPECT().ExpireKeeper(mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	a := &Activities{runs: runs, timeFn: time.Now}
	a.OnEnd(func(_ context.Context, tenantID string, id bson.ObjectID) error {
		require.Equal(t, "t", tenantID)
		ended = append(ended, id)
		return tell
	})
	var s testsuite.WorkflowTestSuite
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(a.Check)
	val, err := env.ExecuteActivity(a.Check, Input{TenantID: "t", RunID: run.ID.Hex()})
	var res CheckResult
	if err == nil {
		require.NoError(t, val.Get(&res))
	}
	return res.Over, failed, ended, err
}

func TestCheck_TellsThatARunIsOver(t *testing.T) {
	over, _, ended, err := check(t, &model.Run{State: model.RunCleaned}, nil)
	require.NoError(t, err)
	require.True(t, over)
	require.Len(t, ended, 1)

	over, _, ended, err = check(t, &model.Run{State: model.RunRunning}, nil)
	require.NoError(t, err)
	require.False(t, over)
	require.Empty(t, ended)

	_, _, _, err = check(t, &model.Run{State: model.RunCleaned}, errors.New("no database"))
	require.Error(t, err, "it is told again")
}

// While a lost run is live no other run of the orchestrator can start.
func TestCheck_ALostOrchestratorRunWaitsForNobody(t *testing.T) {
	lost := func(r model.Run) (over, failed bool) {
		r.KeeperSession, r.Mode = true, model.ModeAuto
		over, failed, _, err := check(t, &r, nil)
		require.NoError(t, err)
		return over, failed
	}
	own := model.Orchestration{Orchestrator: &model.OrchestratorJob{}}
	silent := time.Now().Add(-time.Hour)
	for _, r := range []model.Run{{State: model.RunRunning, LastBeatAt: &silent}, {State: model.RunOffline}, {State: model.RunPreparing, KeeperIssue: model.KeeperLost}} {
		r.Orchestration = own
		over, failed := lost(r)
		require.True(t, over && failed, r.State)
	}
	over, failed := lost(model.Run{State: model.RunRunning, Orchestration: own})
	require.False(t, over || failed, "a healthy one goes on")
	over, failed = lost(model.Run{State: model.RunPreparing, KeeperIssue: model.KeeperLost})
	require.False(t, over || failed, "work on a task waits for its person")
}

// Nobody is beside a run that an orchestrator started, and it keeps a place.
func TestCheck_ALostRunOfAnOrchestratorWaits15Minutes(t *testing.T) {
	ago := func(d time.Duration) *time.Time { at := time.Now().Add(-d); return &at }
	executor := model.Orchestration{Slot: "executor-1"}
	for name, c := range map[string]struct {
		run    model.Run
		from   model.Orchestration
		lostAt *time.Time
		reason string
	}{
		"its computer went away":      {model.Run{State: model.RunOffline, KeeperIssue: model.KeeperExpired}, executor, ago(model.AnswerTime), "its computer went away, and nobody came within 15 minutes"},
		"its agent stopped":           {model.Run{State: model.RunPreparing, KeeperIssue: model.KeeperBlocked}, executor, ago(model.AnswerTime), "its agent process stopped, and nobody came within 15 minutes"},
		"its agent is out of reach":   {model.Run{State: model.RunPreparing, KeeperIssue: model.KeeperLost}, executor, ago(model.AnswerTime), "its runner lost contact with the agent, and nobody came within 15 minutes"},
		"a person still has time":     {model.Run{State: model.RunOffline, KeeperIssue: model.KeeperExpired}, executor, ago(model.AnswerTime - time.Minute), ""},
		"it was lost once, works now": {model.Run{State: model.RunRunning}, executor, ago(time.Hour), ""},
		"its folder is being removed": {model.Run{State: model.RunExited, KeeperIssue: model.KeeperLost}, executor, ago(time.Hour), ""},
		"a person's own run":          {model.Run{State: model.RunOffline, KeeperIssue: model.KeeperExpired}, model.Orchestration{}, ago(24 * time.Hour), ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := c.run
			r.KeeperSession, r.Mode, r.Orchestration, r.LostAt = true, model.ModeAuto, c.from, c.lostAt
			require.Equal(t, c.reason, abandoned(&r, time.Now()))
			over, failed, ended, err := check(t, &r, nil)
			require.NoError(t, err)
			require.Equal(t, []bool{c.reason != "", c.reason != ""}, []bool{over, failed})
			require.Equal(t, over, len(ended) == 1, "the orchestrator is woken")
		})
	}
}

// While a lost review of an epic is live no other review of it can start.
func TestCheck_ALostEpicReviewWaitsForNobody(t *testing.T) {
	silent := time.Now().Add(-time.Hour)
	for name, c := range map[string]struct {
		run  model.Run
		ends bool
	}{
		"its computer is silent":    {model.Run{State: model.RunRunning, LastBeatAt: &silent}, true},
		"given up before":           {model.Run{State: model.RunOffline, KeeperIssue: model.KeeperExpired}, true},
		"its agent process died":    {model.Run{State: model.RunRunning, KeeperIssue: model.CodexLost}, true},
		"a healthy one":             {model.Run{State: model.RunRunning}, false},
		"ended, its folder is left": {model.Run{State: model.RunExited}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := c.run
			r.KeeperSession, r.Mode, r.Pipeline, r.Lane = true, model.ModeAuto, model.CodexPipeline, model.EpicLane
			r.ReviewTasks = []string{"DEMO-2"}
			over, failed, _, err := check(t, &r, nil)
			require.NoError(t, err)
			require.Equal(t, []bool{c.ends, c.ends}, []bool{over, failed})
		})
	}
}

// A hung agent answers its computer's heartbeat, so only the time ends its run.
func TestCheck_AnOverdueOrchestratorRunIsStopped(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	for name, c := range map[string]struct {
		age              time.Duration
		at               *time.Time
		person, executor bool
		timedOut         bool
		state            string
		over             bool
		stop             bool
		reason           string
	}{
		"in time":                            {age: 59 * time.Minute},
		"too long":                           {age: time.Hour, stop: true},
		"never got to work":                  {age: time.Hour, state: model.RunPreparing, stop: true},
		"asked a moment ago":                 {age: 64 * time.Minute, at: ago(4 * time.Minute), person: true},
		"its computer does not end it":       {age: 66 * time.Minute, at: ago(5 * time.Minute), person: true, timedOut: true, over: true, reason: model.OrchestratorNotEnded},
		"a person stopped it a moment ago":   {age: 10 * time.Minute, at: ago(4 * time.Minute), person: true},
		"a person's stop is not answered":    {age: 10 * time.Minute, at: ago(5 * time.Minute), person: true, over: true, reason: model.OrchestratorStopIgnored},
		"a person stopped it before":         {age: time.Hour, person: true, stop: true},
		"ended, its computer cleans up":      {age: time.Hour, state: model.RunExited},
		"work on a task takes what it takes": {age: 9 * time.Hour, executor: true},
	} {
		t.Run(name, func(t *testing.T) {
			run := &model.Run{ID: bson.NewObjectID(), TenantID: "t", State: model.RunRunning, KeeperSession: true, Mode: model.ModeAuto, CancelRequested: c.person, CreatedAt: *ago(c.age), UpdatedAt: now, LastBeatAt: &now}
			if c.state != "" {
				run.State = c.state
			}
			if !c.executor {
				run.Orchestrator = &model.OrchestratorJob{OverdueAt: c.at, TimedOut: c.timedOut}
			}
			runs := mocks.NewRunStorage(t)
			runs.EXPECT().Get(mock.Anything, "t", run.ID).Return(run, nil)
			if c.stop {
				runs.EXPECT().StopOverdue(mock.Anything, run, now).Return(true, nil)
			}
			if c.over {
				runs.EXPECT().CloseOverdue(mock.Anything, run, c.reason, now).Return(true, nil)
			} else {
				runs.EXPECT().ReconcileHostedStop(mock.Anything, run).Return(nil, nil).Maybe()
			}
			var s testsuite.WorkflowTestSuite
			env := s.NewTestActivityEnvironment()
			a := &Activities{runs: runs, timeFn: func() time.Time { return now }}
			env.RegisterActivity(a.Check)
			val, err := env.ExecuteActivity(a.Check, Input{TenantID: "t", RunID: run.ID.Hex()})
			require.NoError(t, err)
			var res CheckResult
			require.NoError(t, val.Get(&res))
			require.Equal(t, c.over, res.Over)
		})
	}
}

// Its computer, or the agent process, is lost: that ends the run at once, also when it was
// asked to stop for its silence a moment ago.
func TestCheck_ASilentRunLosesItsComputer(t *testing.T) {
	now := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	asked := now.Add(-time.Minute)
	for reason, c := range map[string]struct{ state, issue string }{
		"its computer went away":                 {model.RunOffline, model.KeeperExpired},
		"its agent process stopped":              {model.RunPreparing, model.KeeperBlocked},
		"its runner lost contact with the agent": {model.RunPreparing, model.KeeperLost},
	} {
		for _, job := range []model.OrchestratorJob{{}, {OverdueAt: &asked, TimedOut: true, Silent: true}, {OverdueAt: &asked, Silent: true}} {
			run := &model.Run{ID: bson.NewObjectID(), TenantID: "t", State: c.state, KeeperIssue: c.issue, KeeperSession: true, LastBeatAt: &now, CreatedAt: now, CancelRequested: job.TimedOut}
			run.Orchestrator = &job
			runs := mocks.NewRunStorage(t)
			runs.EXPECT().Get(mock.Anything, "t", run.ID).Return(run, nil)
			runs.EXPECT().FailLive(mock.Anything, "t", run.ID, reason, now).Return(true, nil) // the storage adds the silence
			var s testsuite.WorkflowTestSuite
			env := s.NewTestActivityEnvironment()
			a := &Activities{runs: runs, timeFn: func() time.Time { return now }}
			env.RegisterActivity(a.Check)
			_, err := env.ExecuteActivity(a.Check, Input{TenantID: "t", RunID: run.ID.Hex()})
			require.NoError(t, err)
		}
	}
}
