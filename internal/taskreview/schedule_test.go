package taskreview

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/temporaltest"
)

// Each scheduled workflow runs its one activity once.
func TestScheduledWorkflows_RunTheirActivity(t *testing.T) {
	for _, c := range []struct {
		name string
		wf   func(workflow.Context) error
		act  string
	}{
		{RecheckWorkflowName, RecheckWorkflow, recheckActivity},
		{DigestWorkflowName, DigestWorkflow, digestActivity},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			env.RegisterWorkflowWithOptions(c.wf, workflow.RegisterOptions{Name: c.name})
			runs := 0
			env.RegisterActivityWithOptions(func(context.Context) error { runs++; return nil }, activity.RegisterOptions{Name: c.act})
			env.ExecuteWorkflow(c.name)
			require.NoError(t, env.GetWorkflowError())
			assert.Equal(t, 1, runs)
		})
	}
}
