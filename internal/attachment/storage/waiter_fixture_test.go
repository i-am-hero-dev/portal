//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	sdkactivity "go.temporal.io/sdk/activity"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/temporaltest/mocks"
)

// activity is what the waiter registers for direct uploads under name.
func activity(t *testing.T, s *attachment.Service, name string) any {
	t.Helper()
	found := map[string]any{}
	w := mocks.NewWorker(t)
	w.EXPECT().RegisterWorkflowWithOptions(mock.Anything, mock.Anything)
	w.EXPECT().RegisterActivityWithOptions(mock.Anything, mock.Anything).Run(func(a any, o sdkactivity.RegisterOptions) {
		found[o.Name] = a
	})
	attachment.RegisterDirectUploads(w, s)
	require.Contains(t, found, name)
	return found[name]
}

// verifyDirect runs the check of an upload as the waiter does.
func verifyDirect(t *testing.T, s *attachment.Service, in attachment.DirectInput) error {
	t.Helper()
	run, ok := activity(t, s, "attachments.verify_staged").(func(context.Context, attachment.DirectInput) error)
	require.True(t, ok)
	return run(context.Background(), in)
}

// dropHeld runs the end of a held file as the waiter does.
func dropHeld(t *testing.T, s *attachment.Service, in attachment.DirectInput) error {
	t.Helper()
	run, ok := activity(t, s, "attachments.expire_one").(func(context.Context, attachment.DirectInput) error)
	require.True(t, ok)
	return run(context.Background(), in)
}
