package objectjob

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/temporaltest"
)

// TestStaged_ObjectIsAlwaysRemoved covers how a direct upload can end. The
// staged object goes only after the PUT grant is over, or a late PUT would
// bring it back.
func TestStaged_ObjectIsAlwaysRemoved(t *testing.T) {
	cases := map[string]struct {
		uploaded  bool
		verifyErr error
		reason    string
	}{
		"checked":         {uploaded: true},
		"check breaks":    {uploaded: true, verifyErr: errors.New("store unavailable"), reason: "could not be checked"},
		"never completed": {reason: "not completed in time"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			in := StagedInput{TenantID: "demo", Deadline: env.Now().Add(2 * time.Minute)}
			checks, reason, removedAt := 0, "", time.Time{}
			env.RegisterActivityWithOptions(func(context.Context, StagedInput) error {
				checks++
				return tc.verifyErr
			}, activity.RegisterOptions{Name: "files.verify_staged"})
			env.RegisterActivityWithOptions(func(_ context.Context, _ StagedInput, why string) error {
				reason = why
				return nil
			}, activity.RegisterOptions{Name: "files.fail_staged"})
			env.RegisterActivityWithOptions(func(context.Context, StagedInput) error {
				removedAt = env.Now()
				return nil
			}, activity.RegisterOptions{Name: "files.cleanup_staged"})
			if tc.uploaded {
				env.RegisterDelayedCallback(func() { env.SignalWorkflow(uploadedSignal, true) }, time.Second)
			}
			env.ExecuteWorkflow(func(ctx workflow.Context, in StagedInput) error { return waitStaged(ctx, in, "files") }, in)
			require.NoError(t, env.GetWorkflowError())
			require.Equal(t, tc.uploaded, checks > 0)
			require.Contains(t, reason, tc.reason)
			require.Equal(t, tc.reason == "", reason == "")
			require.False(t, removedAt.Before(in.Deadline))
		})
	}
}
