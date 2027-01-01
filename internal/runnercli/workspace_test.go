package runnercli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// gitRepo makes a checkout with one commit on main and origin pointing at
// a GitHub URL (nothing is fetched).
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "portal")
	plainRepo.copyTo(t, dir)
	return dir
}

// run is git without the settings of this machine: a command that needs a name
// and has none fails here as it does in CI.
func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.useConfigOnly", "GIT_CONFIG_VALUE_0=true")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

func newWorkspace(t *testing.T, checkout string) *Workspace {
	t.Helper()
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2, Repos: map[string]string{"alice/portal": checkout}}
	return &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now}
}

func TestPrepare_RefusesWhatItDoesNotOwn(t *testing.T) {
	t.Parallel()
	ws := newWorkspace(t, gitRepo(t))
	ctx := context.Background()
	ws.Cfg.github = "file://" + t.TempDir() + "/" // never the real GitHub in a test
	// Not bound: the run would come from a mirror (HERO-199); this repo has none to fetch.
	_, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"other/repo"})
	require.ErrorContains(t, err, "fetch the mirror of other/repo")
	_, err = ws.Prepare(ctx, "r1", "HERO-1", []string{"../../etc"})
	require.ErrorContains(t, err, "bad repo name")
	_, err = ws.Prepare(ctx, "r1", "../x", []string{"alice/portal"})
	require.ErrorContains(t, err, "bad task key")
	stray := filepath.Join(ws.Cfg.DataDir, "runs", "HERO-9", "portal")
	require.NoError(t, os.MkdirAll(stray, 0o700))
	_, err = ws.Prepare(ctx, "r1", "HERO-9", []string{"alice/portal"})
	require.ErrorContains(t, err, "not in runs.json", "an unknown folder is never taken over")
}

func TestDecide(t *testing.T) {
	base := Facts{InRegistry: true, IsOurs: true, TaskClosed: true, Merged: true, Idle: 8 * 24 * time.Hour, Retention: DefaultRetention}
	cases := []struct {
		name    string
		f       func(Facts) Facts
		manual  bool
		discard bool
		remove  bool
	}{
		{"merged and idle", func(f Facts) Facts { return f }, false, false, true},
		{"inside retention", func(f Facts) Facts { f.Idle = time.Hour; return f }, false, false, false},
		{"unmerged", func(f Facts) Facts { f.Merged = false; return f }, false, false, false},
		{"abandoned counts as merged", func(f Facts) Facts { f.Merged, f.Abandoned = false, true; return f }, false, false, true},
		{"uncommitted", func(f Facts) Facts { f.Dirty = true; return f }, false, false, false},
		{"task open", func(f Facts) Facts { f.TaskClosed = false; return f }, false, false, false},
		{"not in registry", func(f Facts) Facts { f.InRegistry = false; return f }, true, true, false},
		{"not a worktree", func(f Facts) Facts { f.IsOurs = false; return f }, true, true, false},
		{"live", func(f Facts) Facts { f.Live = true; return f }, true, true, false},
		{"manual, open task", func(f Facts) Facts { f.TaskClosed, f.Merged = false, false; return f }, true, false, true},
		{"manual, dirty", func(f Facts) Facts { f.Dirty = true; return f }, true, false, false},
		{"manual, dirty, discard", func(f Facts) Facts { f.Dirty = true; return f }, true, true, true},
	}
	for _, c := range cases {
		d := Decide(c.f(base), c.manual, c.discard)
		require.Equal(t, c.remove, d.Remove, c.name+": "+d.Reason)
		require.NotEmpty(t, d.Reason)
	}
}

func TestRepoNameFromRemote(t *testing.T) {
	for _, r := range []string{"git@github.com:alice/portal.git", "https://github.com/alice/portal", "ssh://git@github.com/alice/portal.git"} {
		require.Equal(t, "alice/portal", RepoNameFromRemote(r), r)
	}
}
