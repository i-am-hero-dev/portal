package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// install and uninstall leave a foreign or hand-edited file alone unless
// --force; our own untouched file is replaced and removed freely.
func TestPi_InstallUninstallGuard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	ext := filepath.Join(home, ".pi", "agent", "extensions", "iamhero.ts")
	require.NoError(t, os.MkdirAll(filepath.Dir(ext), 0o755))
	var w bytes.Buffer

	require.NoError(t, os.WriteFile(ext, []byte("my own extension\n"), 0o600))
	require.Error(t, piCmd([]string{"install"}, &w))
	require.Error(t, piCmd([]string{"uninstall"}, &w))
	b, err := os.ReadFile(ext)
	require.NoError(t, err)
	assert.Equal(t, "my own extension\n", string(b))

	require.NoError(t, piCmd([]string{"install", "--force"}, &w))
	require.NoError(t, piCmd([]string{"install"}, &w), "our untouched file updates freely")

	f, err := os.OpenFile(ext, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteString("// edited\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	require.Error(t, piCmd([]string{"install"}, &w))
	require.Error(t, piCmd([]string{"uninstall"}, &w))
	require.NoError(t, piCmd([]string{"uninstall", "--force"}, &w))
	_, err = os.Stat(ext)
	assert.True(t, os.IsNotExist(err))
}

func TestPi_AllowAndDisallow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var w bytes.Buffer
	require.NoError(t, piCmd([]string{"allow", "/w/app"}, &w))
	require.NoError(t, piCmd([]string{"allow", "/w/app"}, &w))
	require.NoError(t, piCmd([]string{"allow", "/w/other"}, &w))
	require.NoError(t, piCmd([]string{"disallow", "/w/other"}, &w))
	b, err := os.ReadFile(filepath.Join(home, ".config", "iamhero", "pi-allow"))
	require.NoError(t, err)
	assert.Equal(t, "/w/app\n", string(b))
}
