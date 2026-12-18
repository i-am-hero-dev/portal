package main

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionrelay"
)

// `codex on <dir>` stores the folders the runner serves, `on` alone keeps
// them, `all` lifts the limit, and folders go with `on` only.
func TestCodexCmd_FoldersLimit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := sessionrelay.CodexFoldersPath(home)
	var out bytes.Buffer

	require.NoError(t, codexCmd([]string{"on", "/w/a", "/w/b"}, &out))
	assert.Equal(t, []string{"/w/a", "/w/b"}, sessionrelay.LoadPiAllow(file))
	require.NoError(t, codexCmd([]string{"on"}, &out))
	assert.Equal(t, []string{"/w/a", "/w/b"}, sessionrelay.LoadPiAllow(file), "on alone keeps the folders")

	out.Reset()
	require.NoError(t, codexCmd([]string{"status"}, &out))
	assert.Contains(t, out.String(), "folders: /w/a, /w/b")

	require.ErrorIs(t, codexCmd([]string{"off", "/w/a"}, &out), errUsage)
	require.NoError(t, codexCmd([]string{"all"}, &out))
	assert.Empty(t, sessionrelay.LoadPiAllow(file))
	assert.FileExists(t, filepath.Join(home, ".config", "iamhero", "codex-channel"))
}
