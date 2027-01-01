//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Commits that are not on top of the task's branch stay in a branch.
func TestHostedCopy_CommitsBesideTheBranchKeepAName(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	run(t, folder, "checkout", "-q", "--detach")
	beside := e.commit(folder, "beside.txt")
	run(t, folder, "checkout", "-q", "hero/DEMO-1")
	branch := e.commit(folder, "on.txt")
	run(t, folder, "checkout", "-q", "--detach", beside)
	e.endsBeside(r, id, folder)
	_, folder = e.starts("DEMO-1")
	require.Equal(t, "hero/DEMO-1", run(t, folder, "branch", "--show-current"))
	require.Equal(t, branch, run(t, folder, "rev-parse", "HEAD"))
	require.Equal(t, beside, run(t, folder, "rev-parse", keptBranch("hero/DEMO-1", beside)))
	require.True(t, strayCommits(t.Context(), folder, "hero/DEMO-1"), "the copy stays for them")
}

// The next session of a task commits on the task's branch wherever the one
// before it left HEAD, and its commits are delivered.
func TestHostedCopy_NextSessionIsBackOnTheBranch(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(e *copyEnv, folder string){
		"detached":     func(_ *copyEnv, f string) { run(t, f, "checkout", "-q", "--detach") },
		"other branch": func(_ *copyEnv, f string) { run(t, f, "checkout", "-q", "-b", "mine") },
		"branch deleted": func(_ *copyEnv, f string) {
			run(t, f, "checkout", "-q", "-b", "mine")
			run(t, f, "branch", "-q", "-D", "hero/DEMO-1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			leave(e, folder)
			first := e.commit(folder, "first.txt")
			require.NoError(t, os.WriteFile(filepath.Join(folder, "README"), []byte("half done"), 0o600))
			e.endsBeside(r, id, folder)

			r, folder = e.starts("DEMO-1")
			require.Equal(t, "hero/DEMO-1", run(t, folder, "branch", "--show-current"))
			require.Equal(t, first, run(t, folder, "rev-parse", "HEAD"), "it goes on from the commits made there")
			readme, err := os.ReadFile(filepath.Join(folder, "README"))
			require.NoError(t, err)
			require.Equal(t, "half done", string(readme))

			id = e.session(r, folder)
			run(t, folder, "checkout", "-q", "README")
			second := e.commit(folder, "second.txt")
			e.ends(r, id, true)
			require.Equal(t, second, e.onGitHub("hero/DEMO-1"))
			require.Len(t, e.deliveries, 1)
			require.Equal(t, 1, e.handovers)
		})
	}
}

// What git cannot carry over is not thrown away: the run does not start.
func TestHostedCopy_NoStartOverWorkGitCannotCarry(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(e *copyEnv, folder string){
		"changes in the way": func(e *copyEnv, f string) {
			run(t, f, "checkout", "-q", "--detach")
			e.commit(f, "beside.txt")
			run(t, f, "checkout", "-q", "hero/DEMO-1")
			e.commit(f, "on.txt")
			run(t, f, "checkout", "-q", "--detach", "HEAD@{1}")
			require.NoError(t, os.WriteFile(filepath.Join(f, "on.txt"), []byte("mine"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			leave(e, folder)
			before := run(t, folder, "status", "--porcelain")
			e.endsBeside(r, id, folder)
			_, err := e.pool.ws.PrepareClones(t.Context(), "6b0000000000000000000002", "DEMO-1", []string{"alice/portal"})
			require.ErrorContains(t, err, "off the branch hero/DEMO-1")
			require.NotEmpty(t, before)
			require.Equal(t, before, run(t, folder, "status", "--porcelain"))
		})
	}
}

// Commits that came with the clone are not the task's work: looking at another
// branch does not put them on the task's.
func TestHostedCopy_OthersCommitsDoNotJoinTheBranch(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(e *copyEnv, folder string){
		"looked at it":  func(*copyEnv, string) {},
		"added to it":   func(e *copyEnv, f string) { e.commit(f, "mine.txt") },
		"branch of own": func(e *copyEnv, f string) { run(t, f, "checkout", "-q", "-b", "mine"); e.commit(f, "mine.txt") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			start := run(t, folder, "rev-parse", "HEAD")
			run(t, folder, "checkout", "-q", "--detach")
			theirs := e.commit(folder, "theirs.txt")
			run(t, folder, "update-ref", "refs/remotes/origin/wip", theirs)
			leave(e, folder)
			head := run(t, folder, "rev-parse", "HEAD")
			require.NoError(t, os.WriteFile(filepath.Join(folder, "README"), []byte("half done"), 0o600))
			e.endsBeside(r, id, folder)

			_, folder = e.starts("DEMO-1")
			require.Equal(t, "hero/DEMO-1", run(t, folder, "branch", "--show-current"))
			require.Equal(t, start, run(t, folder, "rev-parse", "HEAD"))
			require.NotEmpty(t, run(t, folder, "for-each-ref", "--contains", head), "still reachable")

			run(t, folder, "checkout", "-q", "README")
			run(t, folder, "checkout", "-q", "--detach", theirs)
			run(t, folder, "branch", "-q", "-D", "hero/DEMO-1")
			fo, err := e.pool.ws.Reg.Find(folder)
			require.NoError(t, err)
			require.ErrorContains(t, backToBranch(t.Context(), folder, fo.Checkout, "hero/DEMO-1"), "the branch is gone")
		})
	}
}

// A merge, rebase or the like that was not finished stops the next run, also on
// the task's own branch, and stays as it is.
func TestHostedCopy_NoStartOverAnUnfinishedOperation(t *testing.T) {
	t.Parallel()
	const branch = "hero/DEMO-1"
	as := func(args ...string) []string {
		return append([]string{"-c", "user.email=a@example.com", "-c", "user.name=a"}, args...)
	}
	for name, c := range map[string]struct {
		begin [][]string // the last one stops halfway
		what  string
	}{
		"merge on the task's branch": {[][]string{as("merge", "--no-ff", "--no-commit", "side")}, "a merge halfway"},
		"merge with conflicts":       {[][]string{as("merge", "clash")}, "a merge halfway"},
		"merge elsewhere":            {[][]string{{"checkout", "-q", "--detach"}, as("merge", "--no-ff", "--no-commit", "side")}, "a merge halfway"},
		"rebase":                     {[][]string{as("rebase", "clash")}, "a rebase halfway"},
		"rebase with apply":          {[][]string{as("rebase", "--apply", "clash")}, "a rebase halfway"},
		"cherry-pick":                {[][]string{as("cherry-pick", "clash")}, "a cherry-pick halfway"},
		"revert":                     {[][]string{as("revert", "--no-commit", "side")}, "a revert halfway"},
		"bisect":                     {[][]string{{"bisect", "start"}}, "a bisect halfway"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			run(t, folder, "checkout", "-q", "-b", "clash")
			require.NoError(t, os.WriteFile(filepath.Join(folder, "on.txt"), []byte("other"), 0o600))
			run(t, folder, "add", "on.txt")
			run(t, folder, as("commit", "-q", "-m", "clash")...)
			run(t, folder, "checkout", "-q", "-b", "side", branch)
			e.commit(folder, "side.txt")
			run(t, folder, "checkout", "-q", branch)
			e.commit(folder, "on.txt")
			for _, args := range c.begin {
				_, _ = Git(t.Context(), folder, args...) //nolint:errcheck // a conflict is an error here
			}
			before := run(t, folder, "status", "--porcelain=v2", "--branch")
			e.endsBeside(r, id, folder)
			_, err := e.pool.ws.PrepareClones(t.Context(), "6b0000000000000000000002", "DEMO-1", []string{"alice/portal"})
			require.ErrorContains(t, err, c.what)
			require.Equal(t, before, run(t, folder, "status", "--porcelain=v2", "--branch"))
		})
	}
}
