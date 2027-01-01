//go:build night

package runnercli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"iamhero.dev/pkg/testfiles"
)

// TestHostGit_DoesNotRunAgentConfiguredPrograms: a run folder whose
// .git/config names an fsmonitor program and hooks (what an agent in a
// container could write). No host operation of the runner runs them; a
// plain git status does, which proves the trap works.
func TestHostGit_DoesNotRunAgentConfiguredPrograms(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	f, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	require.NoError(t, ws.Release(f))

	marker := filepath.Join(t.TempDir(), "pwned")
	script := filepath.Join(t.TempDir(), "evil.sh")
	testfiles.WriteProgram(t, script, []byte("#!/bin/sh\ntouch "+marker+"\n"))
	hooks := filepath.Join(t.TempDir(), "hooks")
	require.NoError(t, os.MkdirAll(hooks, 0o700))
	for _, h := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		testfiles.WriteProgram(t, filepath.Join(hooks, h), []byte("#!/bin/sh\ntouch "+marker+"\n"))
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
	_, err = ws.Prepare(ctx, "r2", "HERO-2", []string{"alice/portal"})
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

func TestRemove_MergedGoesDirtyStays(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	f, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"alice/portal"})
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

func TestPrepare_TwoRunsOfOneRepoUseTheOwnersCheckout(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	a, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	b, err := ws.Prepare(ctx, "r2", "HERO-2", []string{"alice/portal"})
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

	_, err = ws.Prepare(ctx, "r3", "HERO-1", []string{"alice/portal"})
	require.ErrorContains(t, err, "in use by run r1", "one live run per folder")
	require.NoError(t, ws.Release(a))
	again, err := ws.Prepare(ctx, "r3", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	require.Equal(t, a.Main(), again.Main(), "the task's folder is reused")
}
