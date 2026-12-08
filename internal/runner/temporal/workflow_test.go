package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
)

func TestWorkflow_EndsWhenCheckSaysOver(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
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
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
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
