package runnercli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// leftAfter is longer than any run of these tests: a younger folder may belong
// to a run that is still going, in another worktree.
const leftAfter = 2 * time.Hour

// sweepKilledRuns removes the folders in root that an earlier run of these
// tests left, and the keepers still running from them. A run that panics or is
// killed at its time limit cannot clean up after itself, so the next one does.
func sweepKilledRuns(root string) {
	for _, pattern := range []string{"iha-*", "ihx-*", "ihc-*"} {
		dirs, _ := filepath.Glob(filepath.Join(root, pattern)) //nolint:errcheck // only a bad pattern fails
		for _, dir := range dirs {
			info, err := os.Lstat(dir) //nolint:gosec // our own prefix in /tmp
			if err != nil || !info.IsDir() || utc.Now().Sub(info.ModTime()) < leftAfter {
				continue
			}
			// The same two programs that keepersOf looks for.
			for _, program := range []string{"^" + dir + "/iamhero keep ", "^/bin/sh " + dir + "/claude "} {
				_ = exec.Command("pkill", "-KILL", "-f", program).Run() //nolint:gosec,noctx,errcheck // nothing running is fine
			}
			_ = os.RemoveAll(dir) //nolint:gosec,errcheck // our own prefix; another user's folder stays
		}
	}
}

func TestSweepKilledRuns(t *testing.T) {
	root := t.TempDir()
	mk := func(name string, age time.Duration) string {
		dir := filepath.Join(root, name)
		require.NoError(t, os.Mkdir(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("while :; do sleep 0.1; done\n"), 0o600))
		at := utc.Now().Add(-age)
		require.NoError(t, os.Chtimes(dir, at, at))
		return dir
	}
	old, cli := mk("iha-1", 3*time.Hour), mk("iha-cli-1", 3*time.Hour)
	young, other := mk("iha-2", time.Hour), mk("data", 3*time.Hour)

	left := exec.CommandContext(t.Context(), "/bin/sh", filepath.Join(old, "claude"), "-p") //nolint:gosec // the script above
	require.NoError(t, left.Start())
	ended := make(chan error, 1)
	go func() { ended <- left.Wait() }()

	sweepKilledRuns(root)
	require.NoDirExists(t, old)
	require.NoDirExists(t, cli)
	require.DirExists(t, young, "it may belong to a run that is going on")
	require.DirExists(t, other, "not ours")
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the process left in the old folder still runs")
	}
}
