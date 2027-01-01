package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/temporaltest"
)

func TestWorkflow_EndsWhenCheckSaysOver(t *testing.T) {
	env := temporaltest.NewEnv()
	(&Workflow{}).Register(env)
	acts := &Activities{}
	env.RegisterActivityWithOptions(acts.Check, activityOpts())
	calls := 0
	env.OnActivity(CheckActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, _ Input) (CheckResult, error) {
		calls++
		return CheckResult{Over: calls >= 3}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "t", RunID: "r"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 3, calls, "checks every 30s until the run is over")
}

func TestWorkflow_SignalWakesItBeforeTheTimer(t *testing.T) {
	env := temporaltest.NewEnv()
	(&Workflow{}).Register(env)
	acts := &Activities{}
	env.RegisterActivityWithOptions(acts.Check, activityOpts())
	var at []time.Duration
	start := env.Now()
	calls := 0
	env.OnActivity(CheckActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, _ Input) (CheckResult, error) {
		calls++
		at = append(at, env.Now().Sub(start))
		return CheckResult{Over: calls == 2}, nil
	})
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalChanged, model.RunCleaned) }, 5*time.Second)
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "t", RunID: "r"})
	require.NoError(t, env.GetWorkflowError())
	require.Len(t, at, 2)
	require.Less(t, at[1], 10*time.Second, "the signal, not the 30s timer, triggered the second check")
}

func TestOverdue(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-11 * time.Minute)
	beat := now.Add(-100 * time.Second)
	fresh := now.Add(-10 * time.Second)
	cases := []struct {
		r    model.Run
		want bool
	}{
		{model.Run{State: model.RunQueued, CreatedAt: old}, true},
		{model.Run{State: model.RunQueued, CreatedAt: fresh}, false},
		{model.Run{State: model.RunQueued, CreatedAt: old, Review: &model.ReviewJob{}}, false}, // its machine is busy
		{model.Run{State: model.RunQueued, CreatedAt: old.Add(-20 * time.Minute), Review: &model.ReviewJob{}}, true},
		{model.Run{State: model.RunRunning, LastBeatAt: &beat}, true},
		{model.Run{State: model.RunWaiting, LastBeatAt: &fresh}, false},
		{model.Run{State: model.RunPreparing}, true},
		{model.Run{State: model.RunExited, UpdatedAt: old}, true},
		{model.Run{State: model.RunExited, UpdatedAt: fresh}, false},
		{model.Run{State: model.RunCleaned, UpdatedAt: old}, false},
	}
	for _, c := range cases {
		require.Equal(t, c.want, Overdue(&c.r, now) != "", c.r.State)
	}
}

// What the runner said about a bad end stays when it does not clean up in time.
func TestOverdue_KeepsTheRunnersReason(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	bad, good := -1, 0
	note := "Stopped by owner. Its agent does not answer and may still run: end it on that computer"
	r := model.Run{State: model.RunExited, UpdatedAt: now.Add(-11 * time.Minute), Reason: note, ExitCode: &bad}
	require.Equal(t, note+"; the runner did not report cleanup within 10 minutes", Overdue(&r, now))
	r.ExitCode = &good
	require.Equal(t, "the runner did not report cleanup within 10 minutes", Overdue(&r, now), "an older reason says nothing about a good end")
}

// The run of an orchestrator has no work to save and keeps the only place, so
// it is not waited for as long; a Stop pressed meanwhile gives it no more time.
func TestOverdue_AnExitedOrchestratorRun(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	silent, heard := now.Add(-121*time.Second), now.Add(-119*time.Second)
	job, bad := &model.OrchestratorJob{}, -1
	r := model.Run{State: model.RunExited, Orchestrator: job, LastBeatAt: &silent, UpdatedAt: now, Reason: "the agent did not start", ExitCode: &bad}
	require.Equal(t, "the agent did not start; the runner did not report cleanup within 2 minutes", Overdue(&r, now))
	r.LastBeatAt = &heard
	require.Empty(t, Overdue(&r, now), "its computer still answers")
	r.LastBeatAt, r.Orchestrator = &silent, nil
	require.Empty(t, Overdue(&r, now), "other work may take longer to deliver")
}
