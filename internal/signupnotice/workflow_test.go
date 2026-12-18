package signupnotice

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// S2: a mail that fails once is retried by Temporal; the push activity, which
// already succeeded, is not run again, so the owner gets one push.
func TestWorkflow_MailRetryDoesNotRepush(t *testing.T) {
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	a := &Activities{}
	env.RegisterActivityWithOptions(a.Push, activity.RegisterOptions{Name: PushActivityName})
	env.RegisterActivityWithOptions(a.Mail, activity.RegisterOptions{Name: MailActivityName})

	pushes, mails := 0, 0
	env.OnActivity(PushActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, _ *Input) error { pushes++; return nil })
	env.OnActivity(MailActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, _ *Input) error {
		mails++
		if mails == 1 {
			return errors.New("smtp hiccup")
		}
		return nil
	})
	env.ExecuteWorkflow(WorkflowName, sample())
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 1, pushes)
	require.Equal(t, 2, mails)
}
