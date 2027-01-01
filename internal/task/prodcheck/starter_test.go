package prodcheck

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/workflow"
)

func TestStarter_ReturnsExecutionIDWithoutWaiting(t *testing.T) {
	tc := mocks.NewClient(t)
	run := mocks.NewWorkflowRun(t)
	tc.On("ExecuteWorkflow", mock.Anything, client.StartWorkflowOptions{
		ID: "prod-checks-task", TaskQueue: "queue",
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL, WorkflowExecutionErrorWhenAlreadyStarted: true,
	}, WorkflowName, Input{TenantID: "tenant", TaskID: "task"}).Return(run, nil).Once()
	run.On("GetRunID").Return("run-123").Once()

	id, started, err := NewStarter(tc, "queue").Begin(context.Background(), "tenant", "task")
	require.NoError(t, err)
	require.Equal(t, "run-123", id)
	require.True(t, started)
	run.AssertNotCalled(t, "Get", mock.Anything, mock.Anything)
}

func TestStarter_ReusesTheRunThatGoes(t *testing.T) {
	tc := mocks.NewClient(t)
	tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, WorkflowName, mock.Anything).
		Return(nil, serviceerror.NewWorkflowExecutionAlreadyStarted("already started", "", "run-123")).Once()

	id, started, err := NewStarter(tc, "queue").Begin(context.Background(), "tenant", "task")
	require.NoError(t, err)
	require.Equal(t, "run-123", id)
	require.False(t, started)
}

func TestStarter_Going(t *testing.T) {
	is := func(st enumspb.WorkflowExecutionStatus) *client.WorkflowExecutionDescription {
		return &client.WorkflowExecutionDescription{WorkflowExecutionMetadata: client.WorkflowExecutionMetadata{
			WorkflowExecution: workflow.Execution{RunID: "run-123"}, Status: st,
		}}
	}
	down := errors.New("no temporal")
	for name, tc := range map[string]struct {
		got  *client.WorkflowExecutionDescription
		err  error
		want string
		fail error
	}{
		"it goes":         {got: is(enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING), want: "run-123"},
		"it has ended":    {got: is(enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED)},
		"never checked":   {err: serviceerror.NewNotFound("no such workflow")},
		"nobody can tell": {err: down, fail: down},
	} {
		c := mocks.NewClient(t)
		c.On("DescribeWorkflow", mock.Anything, "prod-checks-task", "").Return(tc.got, tc.err).Once()
		id, err := NewStarter(c, "queue").Going(context.Background(), "task")
		require.ErrorIs(t, err, tc.fail, name)
		require.Equal(t, tc.want, id, name)
	}
}
