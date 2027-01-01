package temporal

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"

	"iamhero.dev/pkg/temporaltest"
)

func TestWeekCountsWorkflow_CountsAgainAfterAnError(t *testing.T) {
	env := temporaltest.NewEnv()
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context) error {
		calls++
		if calls == 1 {
			return errors.New("database is away")
		}
		return nil
	}, activity.RegisterOptions{Name: WeekCountsActivityName})
	env.ExecuteWorkflow(WeekCountsWorkflow)
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 2, calls)
}
