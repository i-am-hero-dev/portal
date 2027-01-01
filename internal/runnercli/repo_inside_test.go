package runnercli

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// ignoredRepo makes a repository with a commit of its own in a folder that git ignores.
func (f *reviewTreesFixture) ignoredRepo(tree string) (file string) {
	f.write(f.checkout, ".git/info/exclude", "build/\n")
	inside := filepath.Join(tree, "build", "demo")
	f.git(tree, "init", "-q", inside)
	f.write(inside, "b.txt", "b\n")
	f.git(inside, "add", ".")
	f.git(inside, "commit", "-q", "-m", "inside")
	return filepath.Join(inside, "b.txt")
}

func TestOldWorktrees_AnIgnoredRepositoryStays(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	other, holds := f.tree("other"), f.tree("holds")
	file := f.ignoredRepo(holds)
	gone, err := f.sweep(t.Context(), utc.Now().Add(oldWorktreeAge+time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []string{other}, gone)
	assert.FileExists(t, file)
}

func TestNoRepoInside(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files []string
		found bool
	}{
		"nothing":          {[]string{"a.txt", ".git/HEAD", ".git/refs/x", ".git/objects/x", ".github/x", "a.git/x"}, false},
		"a worktree's own": {[]string{".git"}, false},
		"repository":       {[]string{".git/HEAD", "a/b/.git/HEAD"}, true},
		"worktree inside":  {[]string{".git", "a/.git"}, true},
		"in node_modules":  {[]string{".git", "node_modules/x/.git/HEAD"}, true},
		"bare":             {[]string{".git", "a/store/HEAD", "a/store/refs/x", "a/store/objects/x"}, true},
		"nearly bare":      {[]string{".git", "a/store/HEAD", "a/store/refs/x"}, false},
	} {
		dir := t.TempDir()
		for _, file := range c.files {
			goCacheFile(t, filepath.Join(dir, file), 1, 0)
		}
		if err := noRepoInside(dir); c.found {
			require.ErrorIs(t, err, errRepoInside, name)
		} else {
			require.NoError(t, err, name)
		}
	}
	dir := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(dir, ".."), filepath.Join(dir, "up")))
	require.NoError(t, noRepoInside(dir), "a link goes, not what it names")
	require.Error(t, noRepoInside(filepath.Join(dir, "none")))
}

func TestFacts_AnIgnoredRepositoryIsWork(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	made, err := ws.Prepare(t.Context(), "r1", "DEMO-1", []string{"alice/portal"})
	require.NoError(t, err)
	require.NoError(t, ws.Release(made))
	f := &reviewTreesFixture{t: t, checkout: checkout}
	file := f.ignoredRepo(made.Main())
	require.ErrorContains(t, ws.Remove(t.Context(), io.Discard, made.Main(), false), "uncommitted")
	assert.FileExists(t, file)
}
