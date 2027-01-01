package runnercli

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A first pairing stores the default data dir; a later one keeps what the
// config has, whatever the default is by then.
func TestSavePairing_DataDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(home, "runner.json"))

	sec, _ := secretsMock(t)
	require.NoError(t, SavePairing(io.Discard, "https://hub.example", "r1", "box", "token", sec))
	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, ".iamhero", "runner"), cfg.DataDir)

	old := filepath.Join(home, "earlier-default")
	cfg.DataDir, cfg.MaxRuns = old, 7
	require.NoError(t, SaveConfig(cfg))
	require.NoError(t, SavePairing(io.Discard, "https://hub.example", "r2", "box", "token", sec))
	cfg, err = LoadConfig()
	require.NoError(t, err)
	require.Equal(t, old, cfg.DataDir)
	require.Equal(t, 7, cfg.MaxRuns)
	require.Equal(t, "r2", cfg.RunnerID)
}

// A broken config is not replaced by a new one: it names the data dir.
func TestSavePairing_BrokenConfigStays(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runner.json")
	t.Setenv("IAMHERO_RUNNER_CONFIG", p)
	require.NoError(t, os.WriteFile(p, []byte(`{"dataDir": "/srv/runner",`), 0o600))
	sec, tok := secretsMock(t)
	require.ErrorContains(t, SavePairing(io.Discard, "https://hub.example", "r1", "box", "token", sec), "fix or remove it")
	raw, err := os.ReadFile(p)
	require.NoError(t, err)
	require.Contains(t, string(raw), "/srv/runner")
	require.Empty(t, *tok)
}
