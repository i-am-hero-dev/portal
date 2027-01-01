package runnercli

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A job that starts with launchd's 256 open files gives the daemon many more.
func TestCodexDaemon_GetsMoreOpenFiles(t *testing.T) {
	argv := daemonArgs("/bin/sh", "-c", "ulimit -n")
	// The outer shell lowers the limit, as launchd does.
	low := append([]string{"-c", `ulimit -S -n 256; exec "$@"`, "sh"}, argv...)
	out, err := exec.CommandContext(t.Context(), "/bin/sh", low...).Output() //nolint:gosec // constants of this test
	require.NoError(t, err)
	assert.Equal(t, "10240", strings.TrimSpace(string(out)))
}

// A running daemon from before the higher limit takes no new session.
func TestCodexDaemon_AnOldOneIsReplacedForNewSessions(t *testing.T) {
	data, err := os.MkdirTemp("/tmp", "ihd-") // a socket path is short
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(data)) })
	dir := filepath.Join(data, "codex", "instance-1")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(data, "codex", "current"), []byte("instance-1"), 0o600))
	var listen net.ListenConfig
	l, err := listen.Listen(t.Context(), "unix", filepath.Join(dir, "rpc"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, l.Close()) })

	instance, err := currentDaemon(t.Context(), data)
	require.NoError(t, err)
	assert.Empty(t, instance)
	require.NoError(t, os.WriteFile(filepath.Join(dir, filesRaised), nil, 0o600))
	instance, err = currentDaemon(t.Context(), data)
	require.NoError(t, err)
	assert.Equal(t, "instance-1", instance)
}
