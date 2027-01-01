//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// The runner stopped after the hub had the exit. The next one delivers.
func TestHostedCopy_NextRunnerFinishes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		finished  bool
		handovers int
	}{"finished": {true, 1}, "not finished": {false, 0}} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			e.commit(folder, "work.txt")
			e.pool.closeWork(t.Context(), r.ID, tc.finished)
			stopping, cancel := context.WithCancel(proto.WithLeaseEpoch(t.Context(), 7))
			cancel()
			require.ErrorIs(t, e.pool.cleanAndReport(stopping, r.ID, id, tc.finished), context.Canceled)
			require.DirExists(t, folder)
			require.NoError(t, e.pool.closeOwn(t.Context(), r.ID))

			e.mu.Lock()
			e.state = model.RunExited
			e.mu.Unlock()
			next := &keeperPool{ws: e.loop.workspace()}
			_, stop := openKeeperPool(t.Context(), e.loop.Hub, e.cfg, zap.NewNop(), next)
			require.NoError(t, next.ws.releaseLeft())
			next.wg.Wait()
			stop()
			require.Equal(t, model.RunCleaned, e.cleaned.State)
			require.Equal(t, tc.handovers, e.handovers)
			require.Len(t, e.deliveries, 1)
			fs, err := next.ws.Reg.List()
			require.NoError(t, err)
			for i := range fs {
				require.Empty(t, fs[i].LiveRun, "nobody holds the folder")
			}
			_, err = next.recordOf(r.ID)
			require.Error(t, err)
		})
	}
}

// A runner that died while it prepared the copy does not lock the task out.
func TestHostedCopy_LeftByACrash(t *testing.T) {
	e := newCopyEnv(t)
	e.starts("DEMO-1")
	_, err := e.loop.workspace().PrepareClones(t.Context(), "r2", "DEMO-1", []string{"alice/portal"})
	require.ErrorContains(t, err, "in use")
	require.NoError(t, e.loop.workspace().releaseLeft())
	e.starts("DEMO-1")
}

// Work beside the branch is nowhere else: the copy stays.
func TestHostedCopy_WorkBesideTheBranchStays(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(e *copyEnv, dir string){
		"stash": func(e *copyEnv, dir string) {
			require.NoError(e.t, os.WriteFile(filepath.Join(dir, "README"), []byte("changed"), 0o600))
			run(e.t, dir, "-c", "user.email=a@example.com", "-c", "user.name=a", "stash", "-q")
		},
		"other branch": func(e *copyEnv, dir string) {
			run(e.t, dir, "checkout", "-q", "-b", "mine")
			e.commit(dir, "mine.txt")
			run(e.t, dir, "checkout", "-q", "hero/DEMO-1")
		},
		"detached": func(e *copyEnv, dir string) {
			run(e.t, dir, "checkout", "-q", "--detach")
			e.commit(dir, "mine.txt")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			leave(e, folder)
			require.Contains(t, e.pool.closeWork(t.Context(), r.ID, true), "its changes stay in its folder")
			e.ends(r, id, true)
			require.DirExists(t, folder)
			require.Zero(t, e.handovers)
		})
	}
}

// A repository the agent made inside its clone has a config of its own: the
// host never runs git there.
func TestUncommitted_NestedRepoRunsNothing(t *testing.T) {
	e := newCopyEnv(t)
	_, folder := e.starts("DEMO-1")
	sub, mark := filepath.Join(folder, "sub"), filepath.Join(t.TempDir(), "ran")
	require.NoError(t, os.MkdirAll(sub, 0o700))
	run(t, sub, "init", "-q")
	e.commit(sub, "x.txt")
	require.NoError(t, os.WriteFile(filepath.Join(sub, ".gitattributes"), []byte("* filter=x\n"), 0o600))
	run(t, sub, "add", ".gitattributes")
	run(t, sub, "-c", "user.email=a@example.com", "-c", "user.name=a", "commit", "-q", "-m", "attributes")
	run(t, folder, "-c", "advice.addEmbeddedRepo=false", "add", "sub")
	run(t, folder, "-c", "user.email=a@example.com", "-c", "user.name=a", "commit", "-q", "-m", "sub")
	run(t, sub, "config", "filter.x.clean", "touch "+mark+"; cat")
	require.NoError(t, os.WriteFile(filepath.Join(sub, "x.txt"), []byte("y.txt"), 0o600))
	require.True(t, uncommitted(t.Context(), folder), "it is kept")
	require.NoFileExists(t, mark)
	plain := func() {
		_, err := Git(t.Context(), folder, "status", "--porcelain")
		require.NoError(t, err)
	}
	plain()
	require.FileExists(t, mark, "a plain status would have run it")
	require.NoError(t, os.Remove(mark))
	require.NoError(t, e.pool.ws.prepareTakeOver(t.Context(), Folders{Repos: []string{folder}}))
	plain()
	require.NoFileExists(t, mark, "the owner takes it over: their git status runs nothing")
	require.True(t, uncommitted(t.Context(), folder), "it is still kept")
}

// A rework session that commits nothing hands over only what it reported: the
// hub looks for the report.
func TestHostedCopy_ReworkWithoutCommits(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.commit(folder, "work.txt")
	e.ends(r, id, true)
	r, folder = e.starts("DEMO-1")
	id = e.session(r, folder)
	require.Empty(t, e.pool.closeWork(t.Context(), r.ID, true))
	e.ends(r, id, true)
	require.Equal(t, []int{2, 1}, []int{e.handovers, e.noCommits})
	require.Len(t, e.deliveries, 1)
}

// An earlier pull request of the task was merged; the rework never left.
func TestHostedCopy_SweepAfterAnEarlierMerge(t *testing.T) {
	e := newCopyEnv(t)
	e.refuse = true
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha := e.commit(folder, "work.txt")
	e.ends(r, id, true)
	ws := e.loop.workspace()
	// The next session of the task did not even start.
	r, _ = e.starts("DEMO-1")
	ws.endCopies(t.Context(), r.ID, zap.NewNop())
	ws.Now = func() time.Time { return utc.Now().Add(60 * 24 * time.Hour) }
	for _, pr := range []string{"merged", "closed"} {
		ws.Sweep(t.Context(), map[string]string{"DEMO-1": "done"}, map[string]string{"DEMO-1": pr}, nil)
		require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"))
	}
}

// The hub closed the run while this machine was away; the next one gets the
// folder with the commits.
func TestHostedCopy_FreedForTheNextRun(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	e.session(r, folder)
	sha := e.commit(folder, "work.txt")
	_, folder = e.starts("DEMO-1")
	require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"))
	require.Zero(t, e.handovers)
	_, err := e.pool.recordOf(r.ID)
	require.Error(t, err)
}

// The next run waits for the delivery of the one before it.
func TestHostedCopy_NextRunWaitsForDelivery(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha := e.commit(folder, "work.txt")
	e.pool.busy.Store(r.ID, true)
	go func() {
		defer e.pool.busy.Delete(r.ID)
		e.pool.closeWork(e.pool.ctx, r.ID, true)
		if err := e.pool.cleanAndReport(proto.WithLeaseEpoch(e.pool.ctx, 7), r.ID, id, true); err != nil {
			t.Error(err)
		}
	}()
	_, folder = e.starts("DEMO-1")
	require.Equal(t, sha, e.onGitHub("hero/DEMO-1"))
	require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"))
	require.Equal(t, 1, e.handovers)
}
