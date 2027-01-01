//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

func TestSweep_RemovesOnlyMergedClosedIdleFolders(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	repo := []string{"alice/portal"}
	dirs := map[string]string{}
	for _, k := range []string{"DEMO-1", "DEMO-2", "DEMO-3", "DEMO-4", "DEMO-5", "DEMO-6"} {
		f, err := ws.Prepare(ctx, "r-"+k, k, repo)
		require.NoError(t, err)
		require.NoError(t, ws.Release(f))
		dirs[k] = f.Main()
	}
	// DEMO-2: a commit that main does not have (pushed, not merged).
	run(t, dirs["DEMO-2"], "-c", "user.email=t@e", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "work")
	// DEMO-6: uncommitted work.
	require.NoError(t, os.WriteFile(filepath.Join(dirs["DEMO-6"], "wip.txt"), []byte("x"), 0o600))
	// DEMO-3 was used recently; DEMO-5's folder is gone from disk.
	later := time.Now().Add(8 * 24 * time.Hour)
	require.NoError(t, ws.Reg.Update(func(fs []Folder) []Folder {
		for i := range fs {
			if fs[i].TaskKey == "DEMO-3" {
				fs[i].LastUsed = later.Add(-2 * 24 * time.Hour)
			}
		}
		return fs
	}))
	require.NoError(t, os.RemoveAll(dirs["DEMO-5"]))
	ws.Now = func() time.Time { return later }

	closed := map[string]string{"DEMO-1": "done", "DEMO-2": "done", "DEMO-3": "done", "DEMO-6": "cancelled"}
	got := map[string]SweepResult{}
	for _, r := range ws.Sweep(ctx, closed, nil, nil) {
		got[r.Path] = r
	}

	require.True(t, got[dirs["DEMO-1"]].Removed, "merged, done, idle 8 days")
	require.Contains(t, got[dirs["DEMO-1"]].Reason, "branch hero/DEMO-1 deleted")
	_, err := os.Stat(dirs["DEMO-1"])
	require.True(t, os.IsNotExist(err))
	require.Equal(t, "its branch is not merged", got[dirs["DEMO-2"]].Reason)
	require.False(t, got[dirs["DEMO-3"]].Removed)
	require.Contains(t, got[dirs["DEMO-3"]].Reason, "removed after", "inside retention: says when")
	require.Equal(t, "the task is still open", got[dirs["DEMO-4"]].Reason)
	require.True(t, got[dirs["DEMO-5"]].Removed)
	require.Contains(t, got[dirs["DEMO-5"]].Reason, "forgotten")
	require.Equal(t, "it has uncommitted changes", got[dirs["DEMO-6"]].Reason, "cancelled but dirty: kept")

	branches := run(t, checkout, "branch", "--list", "hero/*")
	require.NotContains(t, branches, "hero/DEMO-1")
	require.Contains(t, branches, "hero/DEMO-2", "an unmerged branch is never deleted")
	fs, err := ws.Reg.List()
	require.NoError(t, err)
	require.Len(t, fs, 4)
}

// GitHub says what git ancestry cannot: a squash-merged PR is merged, a PR
// closed without a merge abandons the branch. A merged PR
// says nothing of commits made after it.
func TestSweep_PRStatesFromTheHub(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	dirs, closed, merged := map[string]string{}, map[string]string{}, map[string][]proto.MergedBranch{}
	for _, k := range []string{"DEMO-1", "DEMO-2", "DEMO-3", "DEMO-4", "DEMO-5", "DEMO-6"} {
		f, err := ws.Prepare(ctx, "r-"+k, k, []string{"alice/portal"})
		require.NoError(t, err)
		require.NoError(t, ws.Release(f))
		dirs[k], closed[k] = f.Main(), "done"
		commitNamed(t, f.Main(), k+".txt") // not an ancestor of main
	}
	merged["DEMO-1"] = []proto.MergedBranch{squashInto(t, checkout, "hero/DEMO-1")}
	// DEMO-4: work after the merge that never left this machine.
	merged["DEMO-4"] = []proto.MergedBranch{squashInto(t, checkout, "hero/DEMO-4")}
	pending := commitNamed(t, dirs["DEMO-4"], "pending.txt")
	// DEMO-5: merged into a branch that is not the default one.
	merged["DEMO-5"] = []proto.MergedBranch{{Repo: "alice/portal", Branch: "hero/DEMO-5", Head: run(t, dirs["DEMO-5"], "rev-parse", "HEAD"), Commit: run(t, dirs["DEMO-2"], "rev-parse", "HEAD")}}
	// DEMO-6: the merged pull request was of another repo of the task.
	other := squashInto(t, checkout, "hero/DEMO-6")
	other.Repo = "alice/docs"
	merged["DEMO-6"] = []proto.MergedBranch{other}

	ws.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	// "merged" is what older hubs said of any merged PR of the task.
	prs := map[string]string{"DEMO-2": "closed", "DEMO-3": "merged"}
	got := map[string]SweepResult{}
	for _, r := range ws.Sweep(ctx, closed, prs, merged) {
		got[r.Path] = r
	}
	require.True(t, got[dirs["DEMO-1"]].Removed, "squash-merged on GitHub")
	require.Contains(t, got[dirs["DEMO-1"]].Reason, "branch hero/DEMO-1 deleted")
	require.True(t, got[dirs["DEMO-2"]].Removed, "PR closed without merge: abandoned")
	require.NotContains(t, got[dirs["DEMO-2"]].Reason, "deleted", "an unmerged branch stays")
	for _, k := range []string{"DEMO-3", "DEMO-4", "DEMO-5", "DEMO-6"} {
		require.Equal(t, "its branch is not merged", got[dirs[k]].Reason, k)
		require.DirExists(t, dirs[k])
		require.NotEmpty(t, run(t, checkout, "rev-parse", "hero/"+k))
	}
	require.Equal(t, pending, run(t, checkout, "rev-parse", "hero/DEMO-4"))
}

// squashInto puts the work of a branch on main as one new commit, as GitHub's
// squash merge does, and returns the pull request as the hub reports it.
func squashInto(t *testing.T, checkout, branch string) proto.MergedBranch {
	t.Helper()
	head := run(t, checkout, "rev-parse", branch)
	run(t, checkout, "merge", "-q", "--squash", branch)
	return proto.MergedBranch{Repo: "alice/portal", Branch: branch, Head: head, Commit: commitIn(t, checkout, "squashed "+branch)}
}

// Commits on a detached HEAD are on no branch: the folder is all they have.
func TestSweep_CommitsOnNoBranchKeepTheFolder(t *testing.T) {
	t.Parallel()
	ws := newWorkspace(t, gitRepo(t))
	f, err := ws.Prepare(t.Context(), "r1", "DEMO-1", []string{"alice/portal"})
	require.NoError(t, err)
	require.NoError(t, ws.Release(f))
	run(t, f.Main(), "checkout", "-q", "--detach")
	sha := commitNamed(t, f.Main(), "loose.txt")
	ws.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	res := ws.Sweep(t.Context(), map[string]string{"DEMO-1": "done"}, nil, nil)
	require.False(t, res[0].Removed, res[0].Reason)
	require.Equal(t, sha, run(t, f.Main(), "rev-parse", "HEAD"))
}
