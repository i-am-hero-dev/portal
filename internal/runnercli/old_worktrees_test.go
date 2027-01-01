package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
	"iamhero.dev/pkg/utc"
)

// A look with git status and a git gc are no touch.
func TestWorktreeTouched_LooksDoNotCount(t *testing.T) {
	t.Parallel()
	dir, ctx := t.TempDir(), context.Background()
	_, err := Git(ctx, dir, "init", "-q")
	require.NoError(t, err)
	before, err := worktreeTouched(ctx, dir)
	require.NoError(t, err)
	at := utc.Now().Add(time.Hour)
	for _, name := range []string{"index", "logs/HEAD"} {
		goCacheFile(t, filepath.Join(dir, ".git", name), 0, 0)
		require.NoError(t, os.Chtimes(filepath.Join(dir, ".git", name), at, at))
	}
	after, err := worktreeTouched(ctx, dir)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// A file written lately in a deep folder keeps the worktree, also when git
// sees no change.
func TestWorktreeTouched_SeesDeepFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, err := Git(context.Background(), dir, "init", "-q")
	require.NoError(t, err)
	at := utc.Now().Add(time.Hour).Truncate(time.Second)
	goCacheFile(t, filepath.Join(dir, "a", "b", "c"), 1, 0)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "a", "b", "c"), at, at))
	touched, err := worktreeTouched(context.Background(), dir)
	require.NoError(t, err)
	assert.WithinDuration(t, at, touched, time.Second)
}

func TestPathsInUse_NamesTheFolderOfThisTest(t *testing.T) {
	t.Parallel()
	used, err := pathsInUse(context.Background())
	if err != nil {
		t.Skip("no ps or lsof here:", err)
	}
	wd, err := os.Getwd()
	require.NoError(t, err)
	assert.Contains(t, used, realPath(wd))
}

// A list that lsof could not finish says of no folder that it is free.
func TestPathsInUse_PartOfAListIsNone(t *testing.T) {
	bin := t.TempDir()
	testfiles.WriteProgram(t, filepath.Join(bin, "lsof"), []byte("#!/bin/sh\necho n/some/folder\nexit 1\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, err := pathsInUse(t.Context())
	require.ErrorContains(t, err, "list the folders in use")
	o := &oldWorktrees{checkouts: []string{gitRepo(t)}, inUse: pathsInUse}
	gone, err := o.sweep(t.Context(), utc.Now())
	require.Error(t, err)
	assert.Empty(t, gone)
}

func TestUpkeepOldWorktrees_OffByDefault(t *testing.T) {
	t.Parallel()
	select {
	case <-upkeepOldWorktrees(context.Background(), &Config{}, nil):
	default:
		t.Fatal("without dropOldWorktrees nothing may be removed")
	}
}
