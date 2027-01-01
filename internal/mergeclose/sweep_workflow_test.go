package mergeclose

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/temporaltest"
)

func TestSweepWorkflow_OneFailureStopsNoOther(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: sweepWorkflow})
	var looked []Input
	noted := 0
	env.RegisterActivityWithOptions(func(context.Context) ([]Found, error) {
		return []Found{{TenantID: "u1", TaskID: "a", Key: "DEMO-1"}, {TenantID: "u1", TaskID: "b", Key: "DEMO-2"}}, nil
	}, activity.RegisterOptions{Name: findActivity})
	env.RegisterActivityWithOptions(func(context.Context, Input) (string, error) { return "", nil }, activity.RegisterOptions{Name: ActivityName})
	env.RegisterActivityWithOptions(func(context.Context) error { noted++; return nil }, activity.RegisterOptions{Name: noteActivity})
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input) (string, error) {
		if in.TaskID == "a" {
			return "", errors.New("db down")
		}
		looked = append(looked, in)
		return "", nil
	})
	env.ExecuteWorkflow(sweepWorkflow)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []Input{{TenantID: "u1", TaskID: "b", Say: true}}, looked)
	assert.Equal(t, 1, noted)
}
