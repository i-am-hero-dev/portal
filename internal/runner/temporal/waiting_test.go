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

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// fakeRuns serves one run and records claim/release; the rest of the
// RunStorage interface is nil and would panic if the activity touched it.
type fakeRuns struct {
	runner.RunStorage
	run      *model.Run
	claimed  bool
	claims   int
	released int
}

func (f *fakeRuns) Get(context.Context, string, bson.ObjectID) (*model.Run, error) {
	if f.run == nil {
		return nil, runner.ErrRunNotFound
	}
	cp := *f.run
	return &cp, nil
}

// ClaimWaitingPush behaves like the Mongo one: true once per transition.
func (f *fakeRuns) ClaimWaitingPush(context.Context, string, bson.ObjectID) (bool, error) {
	f.claims++
	if f.claimed || f.run.State != model.RunWaiting {
		return false, nil
	}
	f.claimed = true
	return true, nil
}

func (f *fakeRuns) ReleaseWaitingPush(context.Context, string, bson.ObjectID) error {
	f.released++
	f.claimed = false
	return nil
}

type fakeNotifier struct {
	calls []string
	err   error
}

func (n *fakeNotifier) AgentWaiting(_ context.Context, tenantID, runID, agent, taskKey, title string) error {
	n.calls = append(n.calls, tenantID+"|"+runID+"|"+agent+"|"+taskKey+"|"+title)
	return n.err
}

func waitingRun(at time.Time) *model.Run {
	return &model.Run{ID: bson.NewObjectID(), TenantID: "t", TaskKey: "HERO-9", Title: "Fix it", RunnerName: "mac",
		Mode: model.ModeHandsOn, State: model.RunWaiting, WaitingAt: &at}
}

func newAct(runs *fakeRuns, n WaitingNotifier) *Activities {
	return &Activities{runs: runs, waiting: n, timeFn: time.Now}
}

func TestNotifyWaiting_PushesOncePerTransition(t *testing.T) {
	r := waitingRun(time.Now())
	runs, n := &fakeRuns{run: r}, &fakeNotifier{}
	a := newAct(runs, n)
	in := Input{TenantID: "t", RunID: r.ID.Hex()}

	require.NoError(t, a.NotifyWaiting(context.Background(), in))
	require.NoError(t, a.NotifyWaiting(context.Background(), in), "a retry or a duplicate signal")
	require.Equal(t, []string{"t|" + r.ID.Hex() + "|mac|HERO-9|Fix it"}, n.calls)
}

func TestNotifyWaiting_SkipsStaleAndMissing(t *testing.T) {
	r := waitingRun(time.Now())
	r.State = model.RunRunning
	n := &fakeNotifier{}
	a := newAct(&fakeRuns{run: r}, n)
	require.NoError(t, a.NotifyWaiting(context.Background(), Input{TenantID: "t", RunID: r.ID.Hex()}), "owner already answered")
	require.NoError(t, newAct(&fakeRuns{}, n).NotifyWaiting(context.Background(), Input{TenantID: "t", RunID: r.ID.Hex()}), "run gone")
	require.Error(t, newAct(&fakeRuns{run: r}, n).NotifyWaiting(context.Background(), Input{TenantID: "t", RunID: "bad"}))
	require.Empty(t, n.calls)
	require.NoError(t, (&Activities{}).NotifyWaiting(context.Background(), Input{}), "push off: no notifier")
}

func TestNotifyWaiting_FlappingRunIsNotRepeated(t *testing.T) {
	r := waitingRun(time.Now())
	last := r.WaitingAt.Add(-30 * time.Second)
	r.PushedWaitingAt = &last
	runs, n := &fakeRuns{run: r}, &fakeNotifier{}
	require.NoError(t, newAct(runs, n).NotifyWaiting(context.Background(), Input{TenantID: "t", RunID: r.ID.Hex()}))
	require.Empty(t, n.calls)
	require.Zero(t, runs.claims, "the gap is checked before claiming")

	old := r.WaitingAt.Add(-time.Hour)
	r.PushedWaitingAt = &old
	require.NoError(t, newAct(runs, n).NotifyWaiting(context.Background(), Input{TenantID: "t", RunID: r.ID.Hex()}))
	require.Len(t, n.calls, 1, "a later transition pushes again")
}

func TestNotifyWaiting_FailedSendReleasesTheClaim(t *testing.T) {
	r := waitingRun(time.Now())
	runs, n := &fakeRuns{run: r}, &fakeNotifier{err: errors.New("db down")}
	a := newAct(runs, n)
	in := Input{TenantID: "t", RunID: r.ID.Hex()}
	require.Error(t, a.NotifyWaiting(context.Background(), in))
	require.Equal(t, 1, runs.released)

	n.err = nil
	require.NoError(t, a.NotifyWaiting(context.Background(), in), "the retry can claim again")
	require.Len(t, n.calls, 2)
}

func TestWorkflow_WaitingSignalRunsTheNotifyActivityOnce(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	(&Workflow{}).Register(env)
	acts := &Activities{}
	env.RegisterActivityWithOptions(acts.Check, activityOpts())
	env.RegisterActivityWithOptions(acts.NotifyWaiting, activityOptsFor(NotifyWaitingActivityName))
	checks := 0
	env.OnActivity(CheckActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (CheckResult, error) {
		checks++
		return CheckResult{Over: checks >= 4}, nil
	})
	notified := 0
	env.OnActivity(NotifyWaitingActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) error {
		notified++
		return nil
	})
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalChanged, model.RunWaiting) }, 2*time.Second)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalChanged, model.RunRunning) }, 4*time.Second)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalChanged, model.RunWaiting) }, 6*time.Second)
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "t", RunID: "r"})
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 2, notified, "one push per waiting signal, none for running")
}

func TestWorkflow_FailingPushNeverFailsTheRun(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	(&Workflow{}).Register(env)
	acts := &Activities{}
	env.RegisterActivityWithOptions(acts.Check, activityOpts())
	env.RegisterActivityWithOptions(acts.NotifyWaiting, activityOptsFor(NotifyWaitingActivityName))
	checks := 0
	env.OnActivity(CheckActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (CheckResult, error) {
		checks++
		return CheckResult{Over: checks >= 2}, nil
	})
	env.OnActivity(NotifyWaitingActivityName, mock.Anything, mock.Anything).Return(errors.New("push service down"))
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalChanged, model.RunWaiting) }, time.Second)
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "t", RunID: "r"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
}
