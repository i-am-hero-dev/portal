package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A stop that comes while the box builds wins over its late success: nothing is
// swapped in and no head counts as warmed, so the next warm-up builds again.
func TestWarmGoCache_CancelledBeforeTheSwap(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	first, _ := goMirror(t)
	second, _ := goMirror(t)
	var builds int
	ctx, cancel := context.WithCancel(context.Background())
	cw := &cacheWarmer{dataDir: data, build: func(_ context.Context, _, cache, _ string) error {
		builds++
		cancel()
		return os.WriteFile(filepath.Join(cache, "entry"), []byte("late"), 0o600)
	}}

	require.Empty(t, cw.warm(ctx, []string{first, second}), "a stop is no failure")
	require.Equal(t, 1, builds, "the other mirror is left")
	require.NoFileExists(t, filepath.Join(sharedGoCache(data), "entry"))
	require.NoDirExists(t, filepath.Join(data, "gocache", "warm"))

	cw.build = func(_ context.Context, _, _, _ string) error { builds++; return nil }
	require.Len(t, cw.warm(context.Background(), []string{first, second}), 2)
	require.Equal(t, 3, builds)
}
