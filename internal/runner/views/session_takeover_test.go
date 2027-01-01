package views

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/utc"
)

// The session page offers a take over exactly when the task page does.
func TestTakeOverOf(t *testing.T) {
	now := utc.Now()
	m := &model.Runner{ID: bson.NewObjectID(), Name: "studio", LastSeenAt: &now, Status: model.Status{Doctor: []model.Check{{Name: "herdr", Level: model.CheckOK}}}}
	hosted := func(state string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), Mode: model.ModeAuto, Pipeline: model.SessionPipeline, KeeperSession: true, State: state, SessionID: "s", RunnerID: &m.ID, RunnerName: "studio"}
	}
	of := func(r *model.Run, change func(*service.SessionTakeOver), newer ...*model.Run) SessionTakeOverData {
		facts := &service.SessionTakeOver{Runs: append(newer, r), Machines: []*model.Runner{m}, ForAgent: true}
		if change != nil {
			change(facts)
		}
		return TakeOverOf(&service.SessionSnapshot{Run: r, TakeOver: facts}, "alice", &RunsData{Now: now})
	}
	opener := func(state, session, reason string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), Mode: model.ModeHandsOn, TakeOver: true, ResumeSession: "s", State: state, SessionID: session, Reason: reason}
	}

	require.Equal(t, "Take over after this turn", of(hosted(model.RunRunning), nil).Button)
	stopping := hosted(model.RunRunning)
	stopping.CancelRequested = true
	d := of(stopping, nil)
	require.False(t, d.shown(), "a stopping run is offered once it has ended")

	kept := hosted(model.RunCleaned)
	kept.Hosted.Kept = true
	require.Equal(t, "Take over in herdr", of(kept, nil).Button)
	for name, change := range map[string]func(*service.SessionTakeOver){
		"no agent tag": func(f *service.SessionTakeOver) { f.ForAgent = false },
		"review task":  func(f *service.SessionTakeOver) { f.Check = true },
	} {
		d = of(kept, change)
		require.False(t, d.shown(), name)
	}
	d = of(kept, func(f *service.SessionTakeOver) { f.Machines = nil })
	require.Empty(t, d.Button)
	require.Contains(t, d.Refused.Why, "not paired any more")
	d = of(kept, nil, hosted(model.RunRunning))
	require.False(t, d.shown(), "another run of the task works now")

	d = of(kept, nil, opener(model.RunCleaned, "s", ""))
	require.Empty(t, d.Button)
	require.Contains(t, d.Status, "taken over in herdr on studio")
	d = of(kept, nil, opener(model.RunCleaned, "", model.CouldNotStart+": herdr is closed"))
	require.Equal(t, "Take over in herdr", d.Button, "nothing opened, so it can be tried again")
	require.Contains(t, d.Status, "herdr is closed")

	kept.Reason = model.NotTakenOver + "this task is claimed (bot)"
	d = of(kept, nil)
	require.Equal(t, "Take over in herdr", d.Button)
	require.Equal(t, kept.Reason, d.Status, "asked for, and it did not come")
	d = of(kept, func(f *service.SessionTakeOver) { f.Machines = nil })
	require.Empty(t, d.Status, "the reason of now stands alone")
	require.NotNil(t, d.Refused)
	d = of(kept, nil, opener(model.RunCleaned, "s", ""))
	require.Contains(t, d.Status, "taken over in herdr", "a later try worked")
}

func TestTakeOverOf_NotAHostedClaudeSession(t *testing.T) {
	d := TakeOverOf(&service.SessionSnapshot{Run: &model.Run{State: model.RunRunning}}, "alice", &RunsData{})
	require.False(t, d.shown())
}
