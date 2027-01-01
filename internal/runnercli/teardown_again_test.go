//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// A teardown that fails at the end of a run is tried again by the same runner. A
// run that is not over keeps its services.
func TestHostedKit_TeardownIsTriedAgain(t *testing.T) {
	e := newCopyEnv(t)
	ran, broken := e.withRecipe("")
	over, folder := e.starts("DEMO-1")
	e.equips(over, folder)
	works, other := e.starts("DEMO-2")
	e.equips(works, other)
	require.NoError(t, os.WriteFile(broken, nil, 0o600))
	dropKit(e.cfg.DataDir, over.ID, zap.NewNop())
	require.FileExists(t, savedRecipesFile(e.cfg.DataDir, over.ID))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	next := &keeperPool{}
	next.busy.Store(over.ID, true)
	started := make(chan struct{})
	close(started)
	next.tearDownAgain(ctx, e.cfg.DataDir, started, 20*time.Millisecond, zap.NewNop())
	time.Sleep(200 * time.Millisecond)
	require.Equal(t, "setup DEMO-1; setup DEMO-2", ran(), "it fails still")
	require.NoError(t, os.Remove(broken))
	time.Sleep(200 * time.Millisecond)
	require.Equal(t, "setup DEMO-1; setup DEMO-2", ran(), "something else ends this run now")
	// The next run of the task works in the same folder.
	hook := filepath.Join(folder, ".git", "hooks", "pre-commit")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o750))
	require.NoError(t, os.WriteFile(hook, nil, 0o600))
	next.busy.Delete(over.ID)
	require.Eventually(t, func() bool {
		_, err := os.Stat(recipesDir(e.cfg.DataDir, over.ID))
		return os.IsNotExist(err)
	}, 10*time.Second, 20*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	cancel()
	next.wg.Wait()
	require.Equal(t, "setup DEMO-1; setup DEMO-2; teardown DEMO-1", ran())
	require.FileExists(t, savedRecipesFile(e.cfg.DataDir, works.ID))
	require.FileExists(t, hook)
}
