package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
)

func TestWorkflow_RetriesAWaitThenStops(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		if calls < 3 {
			return Result{Action: ActionWait}, nil
		}
		return Result{Action: ActionMerge}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var res Result
	require.NoError(t, env.GetWorkflowResult(&res))
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, 3, calls)
}

func TestWorkflow_WaitingForeverIsBounded(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		return Result{Action: ActionWait}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, waitTries, calls)
}

func TestStarter_StartsOnlyWhenTheProjectOptedIn(t *testing.T) {
	tc := &mocks.Client{}
	req := delivery.AutoMergeRequest{TenantID: "u1", ProjectID: bson.NewObjectID(), TaskID: bson.NewObjectID(), Repo: "a/b", PR: 7, SHA: sha1}

	off := NewStarter(tc, "q", func(context.Context, bson.ObjectID) (bool, error) { return false, nil })
	require.NoError(t, off.Trigger(context.Background(), req))
	tc.AssertNotCalled(t, "ExecuteWorkflow")

	var opts client.StartWorkflowOptions
	tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, WorkflowName, mock.Anything).
		Run(func(a mock.Arguments) { opts = a.Get(1).(client.StartWorkflowOptions) }).Return(nil, nil)
	on := NewStarter(tc, "q", func(context.Context, bson.ObjectID) (bool, error) { return true, nil })
	require.NoError(t, on.Trigger(context.Background(), req))
	assert.Equal(t, "automerge-"+req.TaskID.Hex()+"-7-"+sha1, opts.ID, "one workflow per task, PR and head sha")
	assert.Equal(t, enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, opts.WorkflowIDConflictPolicy)
	assert.Equal(t, "q", opts.TaskQueue)
}
