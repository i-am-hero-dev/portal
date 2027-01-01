//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Main moved between two rounds: the second one has it, and the push of the
// branch is a fast-forward. The merge alone is nothing to deliver.
func TestBranchMain_SecondRoundAfterMainMoved(t *testing.T) {
	e := newCopyEnv(t)
	first := e.round("work.txt", "one")
	moved := e.mainMoves(".github/workflows/ci.yml", "on: push")

	r, folder := e.starts("DEMO-1")
	require.Equal(t, first+" "+moved, run(t, folder, "log", "-1", "--format=%P"))
	require.FileExists(t, filepath.Join(folder, ".github", "workflows", "ci.yml"))
	require.Empty(t, run(t, folder, "status", "--porcelain"))
	require.Empty(t, e.note(folder))
	id := e.session(r, folder)
	second := e.writes(folder, "more.txt", "two")
	e.ends(r, id, true)
	require.Equal(t, second, e.onGitHub("hero/DEMO-1"), "main's change of CI does not stop the push")
	require.Empty(t, e.deliveries[len(e.deliveries)-1].NeedsPR)
	require.NoDirExists(t, folder)

	e.mainMoves("main.txt", "again")
	r, folder = e.starts("DEMO-1")
	id = e.session(r, folder)
	e.ends(r, id, false)
	require.NoDirExists(t, folder, "the merge of the runner is no work that waits")
}

func TestBranchMain_ConflictIsLeftForTheAgent(t *testing.T) {
	e := newCopyEnv(t)
	first := e.round("shared.txt", "branch")
	moved := e.mainMoves("shared.txt", "main")

	r, folder := e.starts("DEMO-1")
	require.Equal(t, first, run(t, folder, "rev-parse", "HEAD"))
	require.Equal(t, moved, run(t, folder, "rev-parse", "MERGE_HEAD"))
	require.Equal(t, "shared.txt", run(t, folder, "diff", "--name-only", "--diff-filter=U"))
	require.Contains(t, e.note(folder), "there are conflicts")
	id := e.session(r, folder)
	e.ends(r, id, false)
	require.DirExists(t, folder)

	// The next agent finds the same merge, also when main has moved on.
	e.mainMoves("later.txt", "later")
	r, folder = e.starts("DEMO-1")
	require.Equal(t, moved, run(t, folder, "rev-parse", "MERGE_HEAD"))
	require.Contains(t, e.note(folder), "there are conflicts")
	id = e.session(r, folder)
	solved := e.writes(folder, "shared.txt", "both")
	require.Equal(t, first+" "+moved, run(t, folder, "log", "-1", "--format=%P"))
	e.ends(r, id, true)
	require.Equal(t, solved, e.onGitHub("hero/DEMO-1"))
}

// After the squash merge nothing of the old branch is merged again, also when
// the runner had merged main into it before.
func TestBranchMain_RoundAfterTheSquashMerge(t *testing.T) {
	e := newCopyEnv(t)
	e.round("work.txt", "one")
	e.mainMoves("main.txt", "main")
	e.round("more.txt", "two")
	squashed := e.squash("main")
	_, folder := e.starts("DEMO-1")
	require.Equal(t, squashed, run(t, folder, "rev-parse", "HEAD"))
	require.Empty(t, e.note(folder))
}

func TestBranchMain_UncommittedWorkIsNotMergedOver(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	first := e.writes(folder, "work.txt", "one")
	require.NoError(t, os.WriteFile(filepath.Join(folder, "work.txt"), []byte("half"), 0o600))
	e.ends(r, id, true)
	e.mainMoves("main.txt", "main")
	_, folder = e.starts("DEMO-1")
	require.Equal(t, first, run(t, folder, "rev-parse", "HEAD"))
	text, err := os.ReadFile(filepath.Join(folder, "work.txt"))
	require.NoError(t, err)
	require.Equal(t, "half", string(text))
	require.Contains(t, e.note(folder), "uncommitted changes")
	require.Contains(t, e.note(folder), copiedDefault)
}

// Any other merge left halfway still stops the start.
func TestBranchMain_AnotherMergeIsRefused(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.writes(folder, "shared.txt", "one")
	run(t, folder, "checkout", "-q", "-b", "side", "HEAD~1")
	e.writes(folder, "shared.txt", "two")
	run(t, folder, "checkout", "-q", "hero/DEMO-1")
	_, err := Git(t.Context(), folder, "-c", "user.email=a@example.com", "-c", "user.name=a", "merge", "-q", "side")
	require.Error(t, err)
	e.ends(r, id, false)
	next := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7, Mode: model.ModeAuto, TaskKey: "DEMO-1", Repos: []string{"alice/portal"}, MCPToken: "fixture"}
	_, err = e.loop.hostedFolder(proto.WithLeaseEpoch(t.Context(), 7), next)
	require.ErrorContains(t, err, "left a merge halfway")
}

// A worktree of a hands-on run is brought up to date the same way.
func TestBranchMain_Worktree(t *testing.T) {
	t.Parallel()
	checkout, other := pushedBranch(t)
	ws := newWorkspace(t, checkout)
	repos := []string{"alice/portal"}
	e := &copyEnv{t: t, other: other}
	prepare := func(id string) string {
		f, err := ws.Prepare(t.Context(), id, "HERO-1", repos)
		require.NoError(t, err)
		require.NoError(t, ws.bringUpToDate(t.Context(), id, f, nil))
		require.NoError(t, ws.Release(f))
		return f.Main()
	}
	pushed := run(t, other, "rev-parse", "HEAD")
	dir := prepare("r1")
	require.Equal(t, pushed, run(t, dir, "rev-parse", "HEAD"), "it starts at origin's tip")

	run(t, other, "push", "-q", "origin", e.writes(other, "third.txt", "3")+":hero/HERO-1")
	pushed = run(t, other, "rev-parse", "HEAD")
	moved := e.mainMoves("main.txt", "main")
	require.Equal(t, dir, prepare("r2"))
	require.Equal(t, pushed+" "+moved, run(t, dir, "log", "-1", "--format=%P"))
	require.Empty(t, run(t, dir, "status", "--porcelain"))

	// A merge that a person began there is not touched, also one of main.
	e.mainMoves("third.txt", "main")
	run(t, checkout, "fetch", "-q", "origin")
	_, err := Git(t.Context(), dir, "-c", "user.email=a@example.com", "-c", "user.name=a", "merge", "-q", "origin/main")
	require.Error(t, err)
	prepare("r2b")
	require.Contains(t, ws.behindNote(t.Context(), []string{dir}), "It is not yours")
	run(t, dir, "merge", "--abort")
	e.mainMoves("later.txt", "later")
	run(t, dir, "checkout", "-q", "-b", "side", "HEAD~1")
	e.writes(dir, "third.txt", "side")
	run(t, dir, "checkout", "-q", "hero/HERO-1")
	e.writes(dir, "third.txt", "mine")
	_, err = Git(t.Context(), dir, "-c", "user.email=a@example.com", "-c", "user.name=a", "merge", "-q", "side")
	require.Error(t, err)
	theirs := run(t, dir, "rev-parse", "MERGE_HEAD")
	prepare("r3")
	require.Equal(t, theirs, run(t, dir, "rev-parse", "MERGE_HEAD"))
	require.Contains(t, ws.behindNote(t.Context(), []string{dir}), "It is not yours")
	run(t, dir, "merge", "--abort")
	put(t, filepath.Join(dir, "new.txt"), "half")
	prepare("r4")
	require.Contains(t, ws.behindNote(t.Context(), []string{dir}), "origin/main")
}

// A branch that is merged already is no start for new work.
func TestBranchMain_WorktreeOfAMergedBranch(t *testing.T) {
	t.Parallel()
	checkout, other := pushedBranch(t)
	ws := newWorkspace(t, checkout)
	head := run(t, other, "rev-parse", "HEAD")
	run(t, other, "checkout", "-q", "-B", "main", "origin/main")
	run(t, other, "-c", "user.email=o@example.com", "-c", "user.name=o", "merge", "-q", "--squash", "hero/HERO-1")
	run(t, other, "-c", "user.email=o@example.com", "-c", "user.name=o", "commit", "-q", "-m", "squashed")
	run(t, other, "push", "-q", "origin", "main")
	squashed := run(t, other, "rev-parse", "HEAD")
	merged := proto.MergedBranch{Repo: "alice/portal", Branch: "hero/HERO-1", Head: head, Commit: squashed}
	f, err := ws.Prepare(t.Context(), "r1", "HERO-1", []string{"alice/portal"}, merged)
	require.NoError(t, err)
	require.Equal(t, squashed, run(t, f.Main(), "rev-parse", "HEAD"))
	require.Equal(t, "hero/HERO-1", run(t, f.Main(), "branch", "--show-current"))
	rec, err := ws.Reg.Find(f.Main())
	require.NoError(t, err)
	require.Equal(t, head, rec.MergedTip, "the push may replace just that commit")
}
