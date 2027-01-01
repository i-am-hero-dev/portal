package refresh

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/temporaltest"
)

// readsDoing has no line to read, and does something during each read.
func readsDoing(t *testing.T, during func()) *mocks.AllLines {
	all := mocks.NewAllLines(t)
	all.EXPECT().OfRepo(mock.Anything, "acme/app").RunAndReturn(func(context.Context, string) ([]model.Line, error) {
		during()
		return nil, nil
	})
	return all
}

func TestWorkflow_SignalsDuringAReadCauseOneMore(t *testing.T) {
	env := temporaltest.NewEnv()
	reads := 0
	Register(env, &Activity{Log: zap.NewNop(), All: readsDoing(t, func() {
		if reads++; reads == 1 {
			for range 3 {
				env.SignalWorkflow(againSignal, nil)
			}
		}
	})})
	env.ExecuteWorkflow(WorkflowName, "acme/app")
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, 2, reads)
}

func TestWorkflow_ANeverQuietRepoStartsANewHistory(t *testing.T) {
	env := temporaltest.NewEnv()
	reads := 0
	Register(env, &Activity{Log: zap.NewNop(), All: readsDoing(t, func() { reads++; env.SignalWorkflow(againSignal, nil) })})
	env.ExecuteWorkflow(WorkflowName, "acme/app")
	var next *workflow.ContinueAsNewError
	require.ErrorAs(t, env.GetWorkflowError(), &next)
	assert.Equal(t, maxReads, reads)
}
