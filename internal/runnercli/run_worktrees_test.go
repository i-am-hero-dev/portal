//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestDropEnded(t *testing.T) {
	t.Parallel()
	commit := func(t *testing.T, dir string) {
		run(t, dir, "-c", "user.email=t@e", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "work")
	}
	for name, tc := range map[string]struct {
		work func(t *testing.T, ws *Workspace, dir string)
		gone bool
	}{
		"nothing done": {func(*testing.T, *Workspace, string) {}, true},
		"commits on GitHub": {func(t *testing.T, _ *Workspace, dir string) {
			commit(t, dir)
			run(t, dir, "update-ref", "refs/remotes/origin/hero/DEMO-1", "HEAD")
		}, true},
		"commits only here": {func(t *testing.T, _ *Workspace, dir string) { commit(t, dir) }, false},
		"a changed file": {func(t *testing.T, _ *Workspace, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "wip.txt"), []byte("x"), 0o600))
		}, false},
		"another run has it": {func(t *testing.T, ws *Workspace, _ string) {
			_, err := ws.Prepare(t.Context(), "r2", "DEMO-1", []string{"alice/portal"})
			require.NoError(t, err)
		}, false},
		"the clone of an agent": {func(t *testing.T, ws *Workspace, _ string) {
			require.NoError(t, ws.Reg.Update(func(fs []Folder) []Folder { fs[0].Kind = KindClone; return fs }))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkout := gitRepo(t)
			ws := newWorkspace(t, checkout)
			f, err := ws.Prepare(t.Context(), "r1", "DEMO-1", []string{"alice/portal"})
			require.NoError(t, err)
			require.NoError(t, ws.Release(f))
			tc.work(t, ws, f.Main())
			tip := run(t, checkout, "rev-parse", "hero/DEMO-1")
			gone := ws.dropEnded(t.Context(), f, zap.NewNop())
			assert.Equal(t, tip, run(t, checkout, "rev-parse", "hero/DEMO-1"), "the branch stays")
			if !tc.gone {
				assert.Empty(t, gone)
				assert.DirExists(t, f.Main())
				return
			}
			assert.Equal(t, f.Repos, gone)
			assert.NoDirExists(t, f.Main())
			assert.NotContains(t, run(t, checkout, "worktree", "list"), "DEMO-1")
			again, err := ws.Prepare(t.Context(), "r3", "DEMO-1", []string{"alice/portal"})
			require.NoError(t, err, "the next run of the task makes it again")
			assert.Equal(t, tip, run(t, again.Main(), "rev-parse", "HEAD"))
		})
	}
}

// Whatever ends a run, its worktree goes.
func TestLoop_TheWorktreeGoesWithItsRun(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cancel, gone bool
		cmd          []string
	}{
		"it ended":           {cmd: []string{"sleep", "0.05"}},
		"it failed":          {cmd: []string{"false"}},
		"the owner stops it": {cancel: true, cmd: []string{"sleep", "120"}},
		"the hub ended it":   {gone: true, cmd: []string{"sleep", "120"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkout := gitRepo(t)
			hub := &scriptHub{
				runs: []*proto.Run{{ID: runA, TaskKey: "DEMO-1", Mode: model.ModeTest, Repos: []string{"alice/portal"}}}, folders: map[string]bool{},
				cancel: tc.cancel, gone: tc.gone,
			}
			l := newLoop(t, hub.mock(t), tc.cmd...)
			l.Cfg.Repos = map[string]string{"alice/portal": checkout}
			runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
			assert.NoDirExists(t, filepath.Join(l.Cfg.DataDir, "runs", "DEMO-1", "portal"))
			assert.NotContains(t, run(t, checkout, "worktree", "list"), "DEMO-1")
			if tc.cancel {
				return // it may come while the folder is being made
			}
			hub.mu.Lock()
			defer hub.mu.Unlock()
			assert.Contains(t, hub.folders, filepath.Join(l.Cfg.DataDir, "runs", "DEMO-1", "portal"), "the run had it")
		})
	}
}
