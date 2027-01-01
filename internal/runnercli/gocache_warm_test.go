package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// goMirror makes a bare mirror whose default branch has a go.mod, and
// returns the mirror and the work repo that pushes to it.
func goMirror(t *testing.T) (mirror, work string) {
	t.Helper()
	mirror = filepath.Join(t.TempDir(), "m.git")
	require.NoError(t, os.MkdirAll(mirror, 0o700))
	run(t, mirror, "init", "-q", "--bare", "-b", "main")
	work = gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(work, "go.mod"), []byte("module x\n"), 0o600))
	run(t, work, "add", "go.mod")
	run(t, work, "commit", "-q", "-m", "go")
	run(t, work, "remote", "set-url", "origin", mirror)
	push(t, work, mirror)
	return mirror, work
}

// push lays the work repo's main out the way a runner mirror holds it:
// origin/main plus origin/HEAD pointing at it, the mirror's own HEAD empty.
func push(t *testing.T, work, mirror string) {
	t.Helper()
	run(t, work, "push", "-q", "origin", "main:refs/remotes/origin/main")
	run(t, mirror, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
}

// sharedEntry reads the one file the fake build writes into the cache.
func sharedEntry(t *testing.T, data string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(sharedGoCache(data), "entry")) //nolint:gosec // test file
	require.NoError(t, err)
	return string(b)
}

// A box that ran replaces the shared cache; the same commit is not
// built twice; a box that failed leaves the shared cache as it was.
func TestWarmGoCache_SwapsOnSuccessOnly(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	mirror, work := goMirror(t)
	ctx := context.Background()
	var builds int
	result := "v1"
	cw := &cacheWarmer{dataDir: data, build: func(_ context.Context, src, cache, _ string) error {
		builds++
		require.FileExists(t, filepath.Join(src, "go.mod"), "the default branch is exported")
		if result == "fail" {
			require.NoError(t, os.WriteFile(filepath.Join(cache, "entry"), []byte("half"), 0o600))
			return errors.New("build failed")
		}
		return os.WriteFile(filepath.Join(cache, "entry"), []byte(result), 0o600)
	}}

	res := cw.warm(ctx, []string{mirror})
	require.Len(t, res, 1)
	require.True(t, res[0].Done, res[0].Reason)
	require.Equal(t, "v1", sharedEntry(t, data))

	require.Empty(t, cw.warm(ctx, []string{mirror}), "same commit: nothing to do")
	require.Equal(t, 1, builds)

	run(t, work, "commit", "-q", "--allow-empty", "-m", "next")
	push(t, work, mirror)
	result = "fail"
	res = cw.warm(ctx, []string{mirror})
	require.False(t, res[0].Done)
	require.Contains(t, res[0].Reason, "build failed")
	require.Equal(t, "v1", sharedEntry(t, data), "a failed box never reaches the shared cache")
	require.NoDirExists(t, filepath.Join(data, "gocache", "warm"))

	// The failure is not recorded: the same commit is tried again and,
	// once the box runs, swapped in.
	result = "v2"
	res = cw.warm(ctx, []string{mirror})
	require.Len(t, res, 1)
	require.True(t, res[0].Done, res[0].Reason)
	require.Equal(t, "v2", sharedEntry(t, data))
	require.Equal(t, 3, builds)
}
