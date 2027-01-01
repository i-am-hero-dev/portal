//go:build night

package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// The merge the runner makes is no work; one that somebody changed is.
func TestOwnCommits(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	e := &copyEnv{t: t}
	base := run(t, dir, "rev-parse", "HEAD")
	name := run(t, dir, "branch", "--show-current")
	run(t, dir, "checkout", "-q", "-b", "task")
	e.writes(dir, "work.txt", "work")
	run(t, dir, "checkout", "-q", name)
	moved := e.writes(dir, "main.txt", "main")
	count := func() int {
		n, err := ownCommits(t.Context(), dir, "task", moved)
		require.NoError(t, err)
		return n
	}
	merge := func(more ...string) {
		run(t, dir, append([]string{"-c", "user.email=o@example.com", "-c", "user.name=o", "merge", "-q", "--no-ff"}, append(more, moved)...)...)
	}
	run(t, dir, "checkout", "-q", "task")
	require.Equal(t, 1, count())
	merge("-m", "plain")
	require.Equal(t, 1, count())

	run(t, dir, "reset", "-q", "--hard", "HEAD~1")
	merge("--no-commit")
	e.writes(dir, "extra.txt", "written during the merge")
	require.Equal(t, 2, count())
	require.Equal(t, base, run(t, dir, "merge-base", "HEAD~1", moved))
}

// A worktree that stayed from before the squash merge moves to the default
// branch as well, and nothing of the old branch is merged into it.
func TestBranchMain_KeptWorktreeAfterTheSquashMerge(t *testing.T) {
	t.Parallel()
	checkout, other := pushedBranch(t)
	ws := newWorkspace(t, checkout)
	prepare := func(id string, prs ...proto.MergedBranch) string {
		f, err := ws.Prepare(t.Context(), id, "HERO-1", []string{"alice/portal"}, prs...)
		require.NoError(t, err)
		require.NoError(t, ws.bringUpToDate(t.Context(), id, f, prs))
		require.NoError(t, ws.Release(f))
		return f.Main()
	}
	dir := prepare("r1")
	head := run(t, dir, "rev-parse", "HEAD")
	run(t, other, "checkout", "-q", "-B", "main", "origin/main")
	run(t, other, "-c", "user.email=o@example.com", "-c", "user.name=o", "merge", "-q", "--squash", "hero/HERO-1")
	run(t, other, "-c", "user.email=o@example.com", "-c", "user.name=o", "commit", "-q", "-m", "squashed")
	run(t, other, "push", "-q", "origin", "main", ":hero/HERO-1")
	squashed := run(t, other, "rev-parse", "HEAD")
	require.Equal(t, dir, prepare("r2", proto.MergedBranch{Repo: "alice/portal", Branch: "hero/HERO-1", Head: head, Commit: squashed}))
	require.Equal(t, squashed, run(t, dir, "rev-parse", "HEAD"))
	require.Equal(t, "hero/HERO-1", run(t, dir, "branch", "--show-current"))
}
