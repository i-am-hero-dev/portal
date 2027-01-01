package questiontriage

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"

	"iamhero.dev/pkg/tenant"
)

func TestStarter_OneWorkflowPerCall(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	tc := &mocks.Client{}
	tc.On("ExecuteWorkflow", mock.Anything, mock.MatchedBy(func(o client.StartWorkflowOptions) bool {
		return o.ID == "questiontriage-t1-Q3" && o.TaskQueue == "main" && o.WorkflowExecutionTimeout == workflowTimeout
	}), WorkflowName, Input{TenantID: "u1", TaskID: "t1", QuestionIDs: []string{"Q3", "Q4"}}).Return(nil, nil).Once()
	require.NoError(t, NewStarter(tc, "main").StartTriage(ctx, "t1", []string{"Q3", "Q4"}))
	require.NoError(t, NewStarter(tc, "main").StartTriage(ctx, "t1", nil))
	tc.AssertExpectations(t)

	down := &mocks.Client{}
	down.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("down"))
	require.Error(t, NewStarter(down, "main").StartTriage(ctx, "t1", []string{"Q1"}))
}
