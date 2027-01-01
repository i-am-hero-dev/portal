//go:build night

package runnercli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The real ps shows a real build and the GOCACHE it was given.
func TestListProcesses_ARealBuild(t *testing.T) {
	t.Parallel()
	dir, cache := demoModule(t, "package demo\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestA(*testing.T) { time.Sleep(time.Minute) }\n"), t.TempDir()
	ctx, stop := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, "go", "test", "./...")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOCACHE="+cache, "GOFLAGS=", "GOWORK=off", "GOTMPDIR=")
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { stop(); _ = cmd.Wait() }) //nolint:errcheck // killed
	require.Eventually(t, func() bool {
		out, err := listProcesses(ctx)
		require.NoError(t, err)
		users, err := parseCacheUsers(out)
		require.NoError(t, err)
		for _, u := range users {
			if u.pid == fmt.Sprint(cmd.Process.Pid) {
				return u.cache == cache && time.Since(u.began) < time.Minute
			}
		}
		return false
	}, 20*time.Second, 50*time.Millisecond)
}

func demoModule(t *testing.T, test string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/demo\n\ngo 1.26\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(test), 0o600))
	return dir
}
