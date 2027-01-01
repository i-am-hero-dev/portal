//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// A hook that starts a background child and then hangs: the timeout must
// take the child down with it, not leave it running (HERO-219).
func TestRunHook_TimeoutKillsTheWholeProcessGroup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	rc := &Recipe{Dir: dir, Repo: "a/b", Folder: dir}
	h := &Hook{Run: "sleep 300 & echo $! > " + pidFile + "; wait", Timeout: 500 * time.Millisecond}

	start := time.Now()
	err := runHook(context.Background(), "setup", h, time.Minute, rc, &proto.Run{ID: "0123456789abcdef", TaskKey: "HERO-1"})
	require.ErrorContains(t, err, "timed out")
	require.Less(t, time.Since(start), 20*time.Second, "the hook returned instead of waiting for the orphan's pipe")

	raw, rerr := os.ReadFile(pidFile) //nolint:gosec // test file
	require.NoError(t, rerr)
	pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
	require.NoError(t, perr)
	eventually(t, func() bool {
		return syscall.Kill(pid, 0) != nil // ESRCH: the child is gone
	}, 5*time.Second, 50*time.Millisecond, "the background child was killed with its group")
}

func TestSnapshotRecipe_RefusesAnOversizedRecipeFolder(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	dir := filepath.Join(repo, RecipeDir)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "run.yaml"), []byte("check:\n  run: 'true'\n"), 0o600))
	// Random-ish bytes so git's tar is as big as the file (tar is not compressed anyway).
	require.NoError(t, os.WriteFile(filepath.Join(dir, "huge.bin"), make([]byte, maxRecipeBytes+(2<<20)), 0o600))
	run(t, repo, "add", RecipeDir)
	run(t, repo, "commit", "-q", "-m", "recipe")
	run(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD") // the default branch has it

	_, err := snapshotRecipe(context.Background(), repo, t.TempDir())
	require.ErrorContains(t, err, "over 10 MB")
}
