package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/temporaltest"
)

// The schedule starts this workflow by its name. What a refresh stores, and that a broken
// one leaves the last good copy, is tested with the store.
func TestReleaseManifest_ScheduledWorkflowRefreshes(t *testing.T) {
	for name, c := range map[string]struct{ failures, calls int }{
		"the store answers": {0, 1},
		"one failure":       {1, 2},
		"it stays silent":   {9, 2},
	} {
		t.Run(name, func(t *testing.T) {
			calls, env := 0, temporaltest.NewEnv()
			registerReleaseManifest(env, func(context.Context) error {
				if calls++; calls <= c.failures {
					return errors.New("object store unavailable")
				}
				return nil
			})
			env.ExecuteWorkflow(releaseManifestWorkflow)
			require.True(t, env.IsWorkflowCompleted())
			require.Equal(t, c.calls, calls)
			require.Equal(t, c.failures >= c.calls, env.GetWorkflowError() != nil)
		})
	}
}
