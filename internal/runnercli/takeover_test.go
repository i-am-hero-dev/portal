package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const sess = "7300d9ad-657f-4f4f-b871-dced0cc773e5"

// runConfig makes a run's claude config with a session for cwd.
func runConfig(t *testing.T, cwd string) string {
	t.Helper()
	cfg := t.TempDir()
	proj := filepath.Join(cfg, "projects", projectDirName(cwd))
	require.NoError(t, os.MkdirAll(proj, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(proj, sess+".jsonl"), []byte(`{"x":1}`), 0o600))
	return cfg
}

func TestKeepSession_CopiesTheRunsSessionIntoTheOwnersClaude(t *testing.T) {
	owner := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", owner)
	const cwd = "/srv/hero-runner/runs/HERO-1"
	cfg := runConfig(t, cwd)
	require.Equal(t, "-srv-hero-runner-runs-HERO-1", projectDirName(cwd))

	require.False(t, haveSession(owner, cwd, sess))
	require.NoError(t, keepSession(cfg, cwd, sess))
	require.True(t, haveSession(owner, cwd, sess), "the owner's claude can --resume it")
	b, err := os.ReadFile(filepath.Join(owner, "projects", projectDirName(cwd), sess+".jsonl"))
	require.NoError(t, err)
	require.Equal(t, `{"x":1}`, string(b))
	require.Error(t, keepSession(cfg, cwd, sess), "an existing file is never overwritten")
}

// What an agent could plant in its writable config folder (HERO-206 review).
func TestKeepSession_RefusesWhatTheAgentPlanted(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	const cwd = "/srv/hero-runner/runs/HERO-1"
	host := filepath.Join(t.TempDir(), "id_rsa")
	require.NoError(t, os.WriteFile(host, []byte("PRIVATE KEY"), 0o600))

	cfg := t.TempDir()
	proj := filepath.Join(cfg, "projects", projectDirName(cwd))
	require.NoError(t, os.MkdirAll(proj, 0o700))
	require.NoError(t, os.Symlink(host, filepath.Join(proj, sess+".jsonl")))
	require.Error(t, keepSession(cfg, cwd, sess), "a symlink out of the config is not followed")

	require.Error(t, keepSession(runConfig(t, cwd), cwd, "../../etc/passwd"), "only a uuid")
	require.Error(t, keepSession(runConfig(t, "/elsewhere"), cwd, sess), "only the folder of this cwd, no glob")
	require.False(t, haveSession(t.TempDir(), cwd, "*"))
}

func TestPrepareTakeOver_MakesTheCloneSafeAndDropsHooks(t *testing.T) {
	ws, _, dir := cloneFor(t)
	hook := filepath.Join(dir, ".git", "hooks", "post-checkout")
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\ntouch /tmp/x\n"), 0o700)) //nolint:gosec // test hook
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n\tfsmonitor = /tmp/evil\n"), 0o600))
	require.NoError(t, ws.prepareTakeOver(Folders{Repos: []string{dir}}))
	require.NoFileExists(t, hook)
	cfg, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	require.NoError(t, err)
	require.NotContains(t, string(cfg), "fsmonitor")
	_, err = ws.takeOverFolder(Folders{}, sess, t.TempDir())
	require.ErrorContains(t, err, "no repository")
}
