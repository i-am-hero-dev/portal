package temporal

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

func TestSweep_StartsOneEmbedPerTenant(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(Sweep, workflow.RegisterOptions{Name: SweepWorkflowName})
	env.RegisterWorkflowWithOptions(EmbedTasks, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context) ([]Input, error) { return nil, nil }, activity.RegisterOptions{Name: findStaleActivity})
	env.OnActivity(findStaleActivity, mock.Anything).Return([]Input{
		{TenantID: "t1", Model: "m", Items: items(2)},
		{TenantID: "t2", Model: "m", Items: items(1)},
	}, nil)
	env.OnWorkflow(WorkflowName, mock.Anything, mock.Anything).Return(nil).Times(2)
	env.ExecuteWorkflow(SweepWorkflowName)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestEmbedWorkflowID_StablePerTenantAndHidesIt(t *testing.T) {
	require.Equal(t, EmbedWorkflowID("t1"), EmbedWorkflowID("t1"))
	require.NotEqual(t, EmbedWorkflowID("t1"), EmbedWorkflowID("t2"))
	require.NotContains(t, EmbedWorkflowID("tenant-abc"), "tenant-abc")
}
