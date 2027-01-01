package sessionrelay

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTerminalAges(t *testing.T) {
	ages, err := terminalAges(`02-07:06:01 codex --approve-for-me
   03:05 /opt/my tools/bin/codex resume
01:00:00 /usr/local/bin/codex app-server proxy
03-14:14:51 /home/alice/.codex/bin/codex app-server --listen unix://
08-23:03:44 /home/alice/.codex/bin/codex app-server daemon pid-update-loop
   00:09 /home/alice/.codex/bin/codex-code-mode-host --listen grpc+stdio://
   00:01 vim codex.go
01:00:01 codex mcp-server
   00:05 codex fix the codex app-server restart
   00:06 ./codex resume
   00:08 /opt/bin/codex why does /usr/bin/codex app-server --listen fail
   00:07 /opt/codex-x86_64-unknown-linux-musl
`)
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{55*time.Hour + 6*time.Minute + time.Second, 3*time.Minute + 5*time.Second, behindProxy, 5 * time.Second, 6 * time.Second, 8 * time.Second, 7 * time.Second}, ages)
	for _, bad := range []string{"5 codex", "x-01:00:00 codex", "a:b codex"} {
		_, err = terminalAges(bad)
		assert.Error(t, err, bad)
	}
}

// The real ps is understood on this system.
func TestCodexTerminals_ReadsThisSystem(t *testing.T) {
	_, err := codexTerminals(context.Background())
	require.NoError(t, err)
}
