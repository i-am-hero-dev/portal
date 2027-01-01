package automerge

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/temporaltest"
)

func (w *world) runWorkflow(t *testing.T) {
	t.Helper()
	env := temporaltest.NewEnv()
	env.SetTestTimeout(time.Minute)
	w.act.Now = env.Now
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(w.act.Run, activityOptions())
	env.ExecuteWorkflow(WorkflowName, w.in)
	require.NoError(t, env.GetWorkflowError())
}
