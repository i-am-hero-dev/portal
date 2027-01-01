package tierlabel_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/tierlabel"
)

func TestWorkflow_ASignalDuringAPassBringsAnotherPass(t *testing.T) {
	for name, tc := range map[string]struct {
		signal bool
		passes int
	}{"asked during the pass": {true, 2}, "not asked": {false, 1}} {
		t.Run(name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.RegisterActivityWithOptions(func(context.Context, tierlabel.Input) error { return nil },
				activity.RegisterOptions{Name: "tier-labels-sync"})
			passes := 0
			env.OnActivity("tier-labels-sync", mock.Anything, mock.Anything).Return(func(context.Context, tierlabel.Input) error {
				passes++
				return nil
			}).After(time.Minute)
			if tc.signal {
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("look", nil) }, 30*time.Second)
			}
			env.ExecuteWorkflow(tierlabel.Workflow, tierlabel.Input{TenantID: "alice", TaskID: "x"})
			require.NoError(t, env.GetWorkflowError())
			assert.Equal(t, tc.passes, passes)
		})
	}
}
