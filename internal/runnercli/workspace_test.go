package runnercli

import (
	"bytes"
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
	dir := filepath.Join(t.TempDir(), "iamhero.dev")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for _, a := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "t"},
		{"remote", "add", "origin", "git@github.com:tggo/iamhero.dev.git"},
		{"commit", "-q", "--allow-empty", "-m", "init"},
	} {
		run(t, dir, a...)
	}
	return dir
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

func newWorkspace(t *testing.T, checkout string) *Workspace {
	t.Helper()
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2, Repos: map[string]string{"tggo/iamhero.dev": checkout}}
	return &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now}
}

func TestPrepare_TwoRunsOfOneRepoUseTheOwnersCheckout(t *testing.T) {
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	a, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	b, err := ws.Prepare(ctx, "r2", "HERO-2", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)

	list := run(t, checkout, "worktree", "list", "--porcelain")
	for _, f := range []string{a.Main(), b.Main()} {
		st, serr := os.Stat(filepath.Join(f, ".git"))
		require.NoError(t, serr)
		require.False(t, st.IsDir(), "a worktree has a .git file, not its own repository: no clone")
		require.Contains(t, list, filepath.Base(filepath.Dir(f)))
	}
	require.Equal(t, "hero/HERO-1", run(t, a.Main(), "branch", "--show-current"))
	require.Equal(t, "main", run(t, checkout, "branch", "--show-current"), "the owner's checkout stays on its branch")

	_, err = ws.Prepare(ctx, "r3", "HERO-1", []string{"tggo/iamhero.dev"})
	require.ErrorContains(t, err, "in use by run r1", "one live run per folder")
	require.NoError(t, ws.Release(a))
	again, err := ws.Prepare(ctx, "r3", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	require.Equal(t, a.Main(), again.Main(), "the task's folder is reused")
}

func TestPrepare_RefusesWhatItDoesNotOwn(t *testing.T) {
	ws := newWorkspace(t, gitRepo(t))
	ctx := context.Background()
	old := githubURL
	githubURL = "file://" + t.TempDir() + "/" // never the real GitHub in a test
	t.Cleanup(func() { githubURL = old })
	// Not bound: the run would come from a mirror (HERO-199); this repo has none to fetch.
	_, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"other/repo"})
	require.ErrorContains(t, err, "fetch the mirror of other/repo")
	_, err = ws.Prepare(ctx, "r1", "HERO-1", []string{"../../etc"})
	require.ErrorContains(t, err, "bad repo name")
	_, err = ws.Prepare(ctx, "r1", "../x", []string{"tggo/iamhero.dev"})
	require.ErrorContains(t, err, "bad task key")
	stray := filepath.Join(ws.Cfg.DataDir, "runs", "HERO-9", "iamhero.dev")
	require.NoError(t, os.MkdirAll(stray, 0o700))
	_, err = ws.Prepare(ctx, "r1", "HERO-9", []string{"tggo/iamhero.dev"})
	require.ErrorContains(t, err, "not in runs.json", "an unknown folder is never taken over")
}

// TestHostGit_DoesNotRunAgentConfiguredPrograms: a run folder whose
// .git/config names an fsmonitor program and hooks (what an agent in a
// container could write). No host operation of the runner runs them; a
// plain git status does, which proves the trap works.
func TestHostGit_DoesNotRunAgentConfiguredPrograms(t *testing.T) {
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	f, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	require.NoError(t, ws.Release(f))

	marker := filepath.Join(t.TempDir(), "pwned")
	script := filepath.Join(t.TempDir(), "evil.sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700)) //nolint:gosec // test script must be executable
	hooks := filepath.Join(t.TempDir(), "hooks")
	require.NoError(t, os.MkdirAll(hooks, 0o700))
	for _, h := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		require.NoError(t, os.WriteFile(filepath.Join(hooks, h), []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700)) //nolint:gosec // test hook
	}
	run(t, checkout, "config", "core.fsmonitor", script)
	run(t, checkout, "config", "core.hooksPath", hooks)
	require.NoError(t, os.WriteFile(filepath.Join(f.Main(), "new.txt"), []byte("x"), 0o600))

	// Every host operation the runner does on a run folder:
	var out bytes.Buffer
	facts, _ := ws.facts(ctx, f.Main())
	require.True(t, facts.Dirty)
	require.NoError(t, ws.List(ctx, &out))
	require.Error(t, ws.Remove(ctx, &out, f.Main(), false))
	_, err = ws.Prepare(ctx, "r2", "HERO-2", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	require.NoError(t, ws.Remove(ctx, &out, f.Main(), true))
	_, err = os.Stat(marker)
	require.True(t, os.IsNotExist(err), "no agent-configured program ran on the host")

	// Control: plain git runs the fsmonitor program.
	cmd := exec.Command("git", "status")
	cmd.Dir = checkout
	_ = cmd.Run() //nolint:errcheck // only the side effect matters
	_, err = os.Stat(marker)
	require.NoError(t, err, "the trap is real: unprotected git ran it")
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

func TestRemove_MergedGoesDirtyStays(t *testing.T) {
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	f, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	var out bytes.Buffer
	require.ErrorContains(t, ws.Remove(ctx, &out, f.Main(), false), "a run is using it")
	require.NoError(t, ws.Release(f))

	require.NoError(t, os.WriteFile(filepath.Join(f.Main(), "wip.txt"), []byte("x"), 0o600))
	require.ErrorContains(t, ws.Remove(ctx, &out, f.Main(), false), "uncommitted")
	require.NoError(t, os.Remove(filepath.Join(f.Main(), "wip.txt")))

	facts, _ := ws.facts(ctx, f.Main())
	require.True(t, facts.Merged, "a branch with no new commits counts as merged into main")
	require.NoError(t, ws.Remove(ctx, &out, f.Main(), false))
	_, err = os.Stat(f.Main())
	require.True(t, os.IsNotExist(err))
	fs, err := ws.Reg.List()
	require.NoError(t, err)
	require.Empty(t, fs)

	require.ErrorContains(t, ws.Remove(ctx, &out, checkout, true), "not in runs.json", "the owner's checkout is never removed")
}

func TestRepoNameFromRemote(t *testing.T) {
	for _, r := range []string{"git@github.com:tggo/iamhero.dev.git", "https://github.com/tggo/iamhero.dev", "ssh://git@github.com/tggo/iamhero.dev.git"} {
		require.Equal(t, "tggo/iamhero.dev", RepoNameFromRemote(r), r)
	}
}
