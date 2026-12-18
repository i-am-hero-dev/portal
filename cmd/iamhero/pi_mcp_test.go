package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// install adds iamhero to both agent folders' mcp.json, keeps other
// servers, writes 0600; uninstall removes only iamhero.
func TestPiMCP_InstallBothFoldersKeepsOthers(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", other)
	t.Setenv("IAMHERO_URL", "")
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".config", "iamhero"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".config", "iamhero", "hook-token"), []byte("tok_abcdefghijklmnopqrstuvwxyz\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(other, "mcp.json"), []byte(`{"mcpServers":{"x":{"url":"https://x"}},"keep":1}`), 0o600))

	var out bytes.Buffer
	require.NoError(t, piMCPInstall(&out, home))
	for _, dir := range []string{filepath.Join(home, ".pi", "agent"), other} {
		p := filepath.Join(dir, "mcp.json")
		st, err := os.Stat(p)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), p)
		var doc map[string]any
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(b, &doc))
		srv := doc["mcpServers"].(map[string]any)["iamhero"].(map[string]any)
		assert.Equal(t, "https://iamhero.dev/mcp", srv["url"])
		assert.Equal(t, "direct", srv["exposure"])
		assert.Equal(t, "Bearer tok_abcdefghijklmnopqrstuvwxyz", srv["headers"].(map[string]any)["Authorization"])
	}
	b, err := os.ReadFile(filepath.Join(other, "mcp.json"))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"x"`)
	assert.Contains(t, string(b), `"keep"`)

	require.NoError(t, piMCPUninstall(home))
	b, err = os.ReadFile(filepath.Join(other, "mcp.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(b), "iamhero")
	assert.Contains(t, string(b), `"x"`)
}
