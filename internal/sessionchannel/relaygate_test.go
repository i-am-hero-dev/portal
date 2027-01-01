package sessionchannel

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The stdio channel stays idle only while a living relay's socket exists.
func TestRelayGate(t *testing.T) {
	dir, err := os.MkdirTemp("", "rg")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	gate := relayGate(dir)
	assert.NoError(t, gate(), "no relay socket")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "iamhero-relay-999999.sock"), nil, 0o600))
	assert.NoError(t, gate(), "a dead relay's leftover socket does not count")

	l, err := net.Listen("unix", filepath.Join(dir, "iamhero-relay-"+strconv.Itoa(os.Getpid())+".sock"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	assert.ErrorIs(t, gate(), errRelayLive)

	assert.NoError(t, relayGate("")(), "no socket folder: poll as before")
}
