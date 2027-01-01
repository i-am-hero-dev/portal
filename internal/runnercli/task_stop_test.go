package runnercli

import (
	"github.com/stretchr/testify/require"
	"iamhero.dev/pkg/utc"
	"testing"
	"time"
)

func TestClosedTaskSweepWaitsForRelease(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	w := newWorkspace(t, checkout)
	w.Cfg.Repos = map[string]string{"acme/demo": checkout}
	folders, err := w.Prepare(t.Context(), "active", "DEMO-1", []string{"acme/demo"})
	require.NoError(t, err)
	w.Now = func() time.Time { return utc.Now().Add(10 * 24 * time.Hour) }
	closed := map[string]string{"DEMO-1": "cancelled"}
	first := w.Sweep(t.Context(), closed, nil, nil)
	require.Len(t, first, 1)
	require.False(t, first[0].Removed)
	require.DirExists(t, folders.Main())
	require.NoError(t, w.Release(folders))
	w.Now = func() time.Time { return utc.Now().Add(20 * 24 * time.Hour) }
	second := w.Sweep(t.Context(), closed, nil, nil)
	require.Len(t, second, 1)
	require.True(t, second[0].Removed, second[0].Reason)
}
