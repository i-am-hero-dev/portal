//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// GitHub still has the merged branch: the next session starts at the default
// branch and its push takes the place of the merged commits.
func TestMergedBranch_NextSessionStartsAtTheDefaultBranch(t *testing.T) {
	e := newCopyEnv(t)
	e.works("work.txt")
	squashed := e.squash("main")

	r, folder := e.starts("DEMO-1")
	require.Equal(t, squashed, run(t, folder, "rev-parse", "HEAD"))
	require.Equal(t, "hero/DEMO-1", run(t, folder, "branch", "--show-current"))
	id := e.session(r, folder)
	sha := e.commit(folder, "next.txt")
	e.ends(r, id, true)
	require.Equal(t, sha, e.onGitHub("hero/DEMO-1"))
	require.Equal(t, sha, run(t, e.github, "rev-list", "main..hero/DEMO-1"), "a pull request shows the new commit only")
	require.Equal(t, 2, e.handovers)
	require.NoDirExists(t, folder)
}

// GitHub removed the branch after the merge, and its last commit came from
// somebody else: this machine never saw it.
func TestMergedBranch_LastCommitIsFetched(t *testing.T) {
	e := newCopyEnv(t)
	e.works("work.txt")
	run(t, e.other, "fetch", "-q", "origin")
	run(t, e.other, "checkout", "-q", "hero/DEMO-1")
	e.commit(e.other, "review.txt")
	run(t, e.other, "push", "-q", "origin", "hero/DEMO-1")
	squashed := e.squash("main")
	run(t, e.github, "update-ref", "refs/pull/1/head", "hero/DEMO-1") // as GitHub keeps it
	run(t, e.other, "push", "-q", "origin", "--delete", "hero/DEMO-1")

	_, folder := e.starts("DEMO-1")
	require.Equal(t, squashed, run(t, folder, "rev-parse", "HEAD"))
}

func TestMergedBranch_CommitsAfterTheMergeAreContinued(t *testing.T) {
	e := newCopyEnv(t)
	e.works("work.txt")
	e.squash("main")
	run(t, e.other, "checkout", "-q", "hero/DEMO-1")
	later := e.commit(e.other, "later.txt")
	run(t, e.other, "push", "-q", "origin", "hero/DEMO-1")

	_, folder := e.starts("DEMO-1")
	require.Equal(t, later, run(t, folder, "rev-parse", "HEAD^1"))
	require.FileExists(t, filepath.Join(folder, "later.txt"))
}

// Merged into a branch that is not the default one: the work is not in the
// default branch, so the session goes on from its own.
func TestMergedBranch_IntoAnotherBranch(t *testing.T) {
	e := newCopyEnv(t)
	sha := e.works("work.txt")
	e.squash("release")
	_, folder := e.starts("DEMO-1")
	require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"))
}

// A copy that stayed on the machine moves too, once it holds nothing of its own.
func TestMergedBranch_KeptCopy(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha := e.commit(folder, "work.txt")
	note := filepath.Join(folder, "note.txt")
	require.NoError(t, os.WriteFile(note, []byte("mine"), 0o600))
	e.ends(r, id, true)
	require.DirExists(t, folder, "kept: it has an uncommitted file")
	squashed := e.squash("main")

	r, folder = e.starts("DEMO-1")
	require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"), "uncommitted work stays where it was made")
	require.FileExists(t, note)
	id = e.session(r, folder)
	e.ends(r, id, true)
	require.NoError(t, os.Remove(note))
	_, folder = e.starts("DEMO-1")
	require.Equal(t, squashed, run(t, folder, "rev-parse", "HEAD"))
}

// New work that could not leave the machine is not mistaken for the merged
// branch GitHub still has, nor held against it.
func TestMergedBranch_UndeliveredWorkGoesOn(t *testing.T) {
	e := newCopyEnv(t)
	e.works("work.txt")
	e.squash("main")
	e.refuse = true
	next := e.works("next.txt")
	require.NotEqual(t, next, e.onGitHub("hero/DEMO-1"))

	e.refuse = false
	r, folder := e.starts("DEMO-1")
	require.Equal(t, next, run(t, folder, "rev-parse", "HEAD"))
	id := e.session(r, folder)
	last := e.commit(folder, "last.txt")
	e.ends(r, id, true)
	require.Equal(t, last, e.onGitHub("hero/DEMO-1"))
}

// Somebody pushes to the merged branch while the session works: their commit
// is not overwritten.
func TestMergedBranch_PushRefusedOverSomebodysCommit(t *testing.T) {
	e := newCopyEnv(t)
	e.works("work.txt")
	e.squash("main")
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.commit(folder, "next.txt")
	run(t, e.other, "checkout", "-q", "hero/DEMO-1")
	theirs := e.commit(e.other, "theirs.txt")
	run(t, e.other, "push", "-q", "origin", "hero/DEMO-1")

	e.ends(r, id, true)
	require.Equal(t, theirs, e.onGitHub("hero/DEMO-1"))
	require.Contains(t, e.deliveries[len(e.deliveries)-1].NeedsPR, "App: git push")
	require.DirExists(t, folder)
}

// The copy and the branch go only when the merge has all of the branch: work
// after an earlier merge stays, whatever the state of the old pull request.
func TestMergedBranch_SweepKeepsLaterWork(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.commit(folder, "work.txt")
	note := filepath.Join(folder, "note.txt")
	require.NoError(t, os.WriteFile(note, []byte("mine"), 0o600))
	e.ends(r, id, true)
	e.squash("main")
	r, folder = e.starts("DEMO-1") // goes on in the kept copy
	id = e.session(r, folder)
	later := e.commit(folder, "later.txt")
	e.ends(r, id, true)
	require.NoError(t, os.Remove(note))
	ws := e.loop.workspace()
	f, err := ws.Reg.Find(folder)
	require.NoError(t, err)
	f.Uncommitted = false // as the next read of the copy finds it
	require.NoError(t, ws.Reg.Put(f))
	ws.Now = func() time.Time { return utc.Now().Add(60 * 24 * time.Hour) }
	sweep := func() string {
		res := ws.Sweep(t.Context(), map[string]string{"DEMO-1": "done"}, nil, map[string][]proto.MergedBranch{"DEMO-1": e.merged})
		return res[0].Reason
	}
	require.Equal(t, "its branch is not merged", sweep())
	require.Equal(t, later, run(t, folder, "rev-parse", "HEAD"))
	require.Equal(t, later, run(t, f.Checkout, "rev-parse", "hero/DEMO-1"))

	e.squash("main")
	_, err = ws.mirror(t.Context(), "r9", "alice/portal") // a run of the repo fetches it
	require.NoError(t, err)
	require.Contains(t, sweep(), "branch hero/DEMO-1 deleted")
	require.NoDirExists(t, folder)
}
