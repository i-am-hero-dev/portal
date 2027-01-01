//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A slow setup (the recipe sleeps) keeps beating; when the hub ends the run
// meanwhile, the work never starts (HERO-180 review).
func TestWork_RunGoneWhilePreparingNeverStarts(t *testing.T) {
	t.Parallel()
	marks := t.TempDir()
	checkout, started := recipeRepo(t, marks), filepath.Join(marks, "started")
	require.NoError(t, os.WriteFile(filepath.Join(checkout, RecipeDir, "run.yaml"), []byte("setup:\n  run: touch "+started+" && sleep 5\nteardown:\n  run: ./teardown.sh\n"), 0o600))
	run(t, checkout, "commit", "-q", "-am", "slow setup")
	hub := &goneHub{goneOnce: started}
	l := newLoop(t, hub.mock(t), "sh", "-c", "touch "+filepath.Join(marks, "worked"))
	l.Beat = 100 * time.Millisecond // the hub ends the run while setup sleeps
	l.Cfg.Repos = map[string]string{"alice/portal": checkout}
	l.Cfg.NoGH = true
	l.work(context.Background(), &proto.Run{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"alice/portal"}})
	require.NotContains(t, hub.seen(), model.RunRunning)
	require.NoFileExists(t, filepath.Join(marks, "worked"), "the work never ran")
	require.FileExists(t, filepath.Join(marks, "teardown-HERO-1"), "what setup made is still taken down")
}
