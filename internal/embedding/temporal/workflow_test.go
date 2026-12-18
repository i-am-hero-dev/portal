package temporal

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func items(n int) []Item {
	out := make([]Item, n)
	for i := range out {
		out[i] = Item{TaskID: "6b08a119d30e38c06cecc548", Hash: "h", Text: "t"}
	}
	return out
}

func vecsFor(_ context.Context, in EmbedInput) ([][]float32, error) {
	out := make([][]float32, len(in.Texts))
	for i := range out {
		out[i] = []float32{1}
	}
	return out, nil
}

func newEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	env.RegisterWorkflow(EmbedTasks)
	env.RegisterActivityWithOptions(vecsFor, activity.RegisterOptions{Name: EmbedActivity})
	env.RegisterActivityWithOptions(func(context.Context, StoreInput) error { return nil }, activity.RegisterOptions{Name: StoreActivity})
	return env
}

func TestEmbedTasks_GPUOkStoresEveryBatch(t *testing.T) {
	env := newEnv(t)
	env.OnActivity(EmbedActivity, mock.Anything, mock.Anything).Return(vecsFor).Times(2) // 20 items = 2 batches
	env.OnActivity(StoreActivity, mock.Anything, mock.Anything).Return(nil).Times(2)
	env.ExecuteWorkflow(EmbedTasks, Input{TenantID: "t1", Model: "bge-m3", Items: items(20)})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestEmbedTasks_GPUFailsCPUTakesOver(t *testing.T) {
	env := newEnv(t)
	calls := 0
	env.OnActivity(EmbedActivity, mock.Anything, mock.Anything).Return(func(ctx context.Context, in EmbedInput) ([][]float32, error) {
		calls++
		if activity.GetInfo(ctx).TaskQueue == QueueGPU {
			return nil, errors.New("gpu-box busy")
		}
		return vecsFor(ctx, in)
	})
	env.OnActivity(StoreActivity, mock.Anything, mock.Anything).Return(nil).Once()
	env.ExecuteWorkflow(EmbedTasks, Input{TenantID: "t1", Model: "bge-m3", Items: items(3)})
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 2, calls, "one gpu attempt (no retry on gpu), then the cpu")
}
