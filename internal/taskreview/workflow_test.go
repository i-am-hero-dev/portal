package taskreview

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

func reviewEnv() *testsuite.TestWorkflowEnvironment {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(Review, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: ReviewActivity})
	env.RegisterActivityWithOptions(func(context.Context, Input, string) error { return nil }, activity.RegisterOptions{Name: UnavailableActivity})
	return env
}

// A review that keeps failing ends with the task let through, once.
func TestWorkflow_FailingReviewLetsTheTaskThrough(t *testing.T) {
	env := reviewEnv()
	env.OnActivity(ReviewActivity, mock.Anything, mock.Anything).Return(temporal.NewNonRetryableApplicationError("bad", "InvalidAnswer", errors.New("bad")))
	unavailable := 0
	env.OnActivity(UnavailableActivity, mock.Anything, mock.Anything, mock.Anything).Return(func(context.Context, Input, string) error {
		unavailable++
		return nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "t", TaskID: "x", Gen: "g"})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, 1, unavailable)
}

func TestWorkflow_SuccessDoesNotLetItThrough(t *testing.T) {
	env := reviewEnv()
	env.OnActivity(ReviewActivity, mock.Anything, mock.Anything).Return(nil)
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "t", TaskID: "x", Gen: "g"})
	require.NoError(t, env.GetWorkflowError())
	env.AssertNotCalled(t, "OnActivity", UnavailableActivity)
}
