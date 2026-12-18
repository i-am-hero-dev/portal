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

func TestGitBytes_StopsAtTheLimit(t *testing.T) {
	repo := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(repo, "big.bin"), make([]byte, 200_000), 0o600))
	run(t, repo, "add", "big.bin")
	run(t, repo, "commit", "-q", "-m", "big")

	out, err := gitBytes(context.Background(), repo, 1<<20, "archive", "--format=tar", "HEAD")
	require.NoError(t, err)
	require.Greater(t, len(out), 200_000, "under the limit the archive comes back whole")

	_, err = gitBytes(context.Background(), repo, 10_000, "archive", "--format=tar", "HEAD")
	require.ErrorIs(t, err, errOutputTooLarge, "over the limit git is stopped, not buffered")
}

func TestSnapshotRecipe_RefusesAnOversizedRecipeFolder(t *testing.T) {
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

// A hook that starts a background child and then hangs: the timeout must
// take the child down with it, not leave it running (HERO-219).
func TestRunHook_TimeoutKillsTheWholeProcessGroup(t *testing.T) {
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
	require.Eventually(t, func() bool {
		return syscall.Kill(pid, 0) != nil // ESRCH: the child is gone
	}, 5*time.Second, 50*time.Millisecond, "the background child was killed with its group")
}

// HERO-289: a failing hook that prints its secret does not put it on the task page.
func TestRunHook_FailedOutputMasksTheSecret(t *testing.T) {
	dir := t.TempDir()
	rc := &Recipe{Dir: dir, Repo: "a/b", Folder: dir}
	h := &Hook{Run: `echo "connecting with $DB_PASSWORD"; exit 3`}
	err := runHook(context.Background(), "setup", h, time.Minute, rc, &proto.Run{ID: "0123456789abcdef", TaskKey: "HERO-1"}, "DB_PASSWORD=s3cr3t-Value-42")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cr3t-Value-42")
	require.Contains(t, err.Error(), "connecting with")
}
