package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

func TestGitBytes_StopsAtTheLimit(t *testing.T) {
	t.Parallel()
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
