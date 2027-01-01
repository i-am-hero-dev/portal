package objectjob

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"

	"iamhero.dev/pkg/temporaltest"
)

func TestRemove_RetriesFailedObjectDelete(t *testing.T) {
	env := temporaltest.NewEnv()
	attempts := 0
	const objectKey = "fixtures/object"
	env.RegisterActivityWithOptions(func(_ context.Context, key string) error {
		require.Equal(t, objectKey, key)
		attempts++
		if attempts == 1 {
			return errors.New("store temporarily unavailable")
		}
		return nil
	}, activity.RegisterOptions{Name: deleteActivity})
	env.ExecuteWorkflow(remove, objectKey)
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 2, attempts)
}
