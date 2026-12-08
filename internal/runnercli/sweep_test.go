package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSweep_RemovesOnlyMergedClosedIdleFolders(t *testing.T) {
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	repo := []string{"tggo/iamhero.dev"}
	dirs := map[string]string{}
	for _, k := range []string{"HERO-1", "HERO-2", "HERO-3", "HERO-4", "HERO-5", "HERO-6"} {
		f, err := ws.Prepare(ctx, "r-"+k, k, repo)
		require.NoError(t, err)
		require.NoError(t, ws.Release(f))
		dirs[k] = f.Main()
	}
	// HERO-2: a commit that main does not have (pushed, not merged).
	run(t, dirs["HERO-2"], "-c", "user.email=t@e", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "work")
	// HERO-6: uncommitted work.
	require.NoError(t, os.WriteFile(filepath.Join(dirs["HERO-6"], "wip.txt"), []byte("x"), 0o600))
	// HERO-3 was used recently; HERO-5's folder is gone from disk.
	later := time.Now().Add(8 * 24 * time.Hour)
	require.NoError(t, ws.Reg.Update(func(fs []Folder) []Folder {
		for i := range fs {
			if fs[i].TaskKey == "HERO-3" {
				fs[i].LastUsed = later.Add(-2 * 24 * time.Hour)
			}
		}
		return fs
	}))
	require.NoError(t, os.RemoveAll(dirs["HERO-5"]))
	ws.Now = func() time.Time { return later }

	closed := map[string]string{"HERO-1": "done", "HERO-2": "done", "HERO-3": "done", "HERO-6": "cancelled"}
	got := map[string]SweepResult{}
	for _, r := range ws.Sweep(ctx, closed, nil) {
		got[r.Path] = r
	}

	require.True(t, got[dirs["HERO-1"]].Removed, "merged, done, idle 8 days")
	require.Contains(t, got[dirs["HERO-1"]].Reason, "branch hero/HERO-1 deleted")
	_, err := os.Stat(dirs["HERO-1"])
	require.True(t, os.IsNotExist(err))
	require.Equal(t, "its branch is not merged", got[dirs["HERO-2"]].Reason)
	require.False(t, got[dirs["HERO-3"]].Removed)
	require.Contains(t, got[dirs["HERO-3"]].Reason, "removed after", "inside retention: says when")
	require.Equal(t, "the task is still open", got[dirs["HERO-4"]].Reason)
	require.True(t, got[dirs["HERO-5"]].Removed)
	require.Contains(t, got[dirs["HERO-5"]].Reason, "forgotten")
	require.Equal(t, "it has uncommitted changes", got[dirs["HERO-6"]].Reason, "cancelled but dirty: kept")

	branches := run(t, checkout, "branch", "--list", "hero/*")
	require.NotContains(t, branches, "hero/HERO-1")
	require.Contains(t, branches, "hero/HERO-2", "an unmerged branch is never deleted")
	fs, err := ws.Reg.List()
	require.NoError(t, err)
	require.Len(t, fs, 4)
}

func TestSweep_NoHubAnswerKeepsEverything(t *testing.T) {
	ws := newWorkspace(t, gitRepo(t))
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	require.NoError(t, ws.Release(f))
	ws.Now = func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }
	res := ws.Sweep(context.Background(), nil, nil)
	require.Len(t, res, 1)
	require.False(t, res[0].Removed, "without task states every task counts as open")
}

// GitHub says what git ancestry cannot: a squash-merged PR is merged, a PR
// closed without a merge abandons the branch (HERO-168 review).
func TestSweep_PRStatesFromTheHub(t *testing.T) {
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ctx := context.Background()
	dirs := map[string]string{}
	for _, k := range []string{"HERO-1", "HERO-2", "HERO-3"} {
		f, err := ws.Prepare(ctx, "r-"+k, k, []string{"tggo/iamhero.dev"})
		require.NoError(t, err)
		require.NoError(t, ws.Release(f))
		dirs[k] = f.Main()
		commitIn(t, f.Main(), "work of "+k) // not an ancestor of main
	}
	ws.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	closed := map[string]string{"HERO-1": "done", "HERO-2": "done", "HERO-3": "done"}
	prs := map[string]string{"HERO-1": "merged", "HERO-2": "closed"}
	got := map[string]SweepResult{}
	for _, r := range ws.Sweep(ctx, closed, prs) {
		got[r.Path] = r
	}
	require.True(t, got[dirs["HERO-1"]].Removed, "squash-merged on GitHub")
	require.Contains(t, got[dirs["HERO-1"]].Reason, "branch hero/HERO-1 deleted")
	require.True(t, got[dirs["HERO-2"]].Removed, "PR closed without merge: abandoned")
	require.NotContains(t, got[dirs["HERO-2"]].Reason, "deleted", "an unmerged branch stays")
	require.Equal(t, "its branch is not merged", got[dirs["HERO-3"]].Reason)
}

// A run that took the folder after the sweep looked keeps it.
func TestSweep_ReserveLosesToALiveRun(t *testing.T) {
	ws := newWorkspace(t, gitRepo(t))
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	ok, err := ws.Reg.Reserve(f.Main())
	require.NoError(t, err)
	require.False(t, ok, "live: not reserved")
	require.NoError(t, ws.Release(f))
	ok, err = ws.Reg.Reserve(f.Main())
	require.NoError(t, err)
	require.True(t, ok)
	_, err = ws.Prepare(context.Background(), "r2", "HERO-1", []string{"tggo/iamhero.dev"})
	require.ErrorContains(t, err, "in use", "a reserved folder is not handed to a run")
}
