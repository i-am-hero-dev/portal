package codelimits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// write makes the file and its folders.
func write(t *testing.T, root, rel, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(text), 0o600))
}

// A file or its folder turns into a link into .git right before it is opened.
func TestOpenIn_SwappedForALinkIntoGit(t *testing.T) {
	for name, swap := range map[string]struct{ at, to string }{
		"the file":   {"dir/a.go", "../.git/config"},
		"its folder": {"dir", ".git"},
	} {
		root := t.TempDir()
		write(t, root, ".git/config", "SECRET-1")
		write(t, root, ".git/a.go", "SECRET-1")
		write(t, root, "dir/a.go", "package a")
		opening = func(part string) {
			if filepath.Base(part) != filepath.Base(swap.at) {
				return
			}
			opening = func(string) {}
			require.NoError(t, os.RemoveAll(filepath.Join(root, swap.at)))
			require.NoError(t, os.Symlink(swap.to, filepath.Join(root, swap.at)))
		}
		t.Cleanup(func() { opening = func(string) {} })

		got, err := readFile(root, "dir/a.go")

		require.ErrorContains(t, err, "dir/a.go is a link into .git", name)
		assert.Empty(t, got, name)
	}
}

// The second link of the chain is outside, in a folder nobody may search: a look there would fail
// with another error.
func TestOpenIn_NothingOutsideIsLookedUp(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "tree"), filepath.Join(base, "out")
	write(t, out, "secret.go", "SECRET-1")
	require.NoError(t, os.Symlink("secret.go", filepath.Join(out, "second")))
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.Symlink("../out/second", filepath.Join(root, "a.go")))
	require.NoError(t, os.Symlink(filepath.Join(out, "second"), filepath.Join(root, "b.go")))
	require.NoError(t, os.Chmod(out, 0))
	t.Cleanup(func() { require.NoError(t, os.Chmod(out, 0o700)) })

	for _, rel := range []string{"a.go", "b.go"} {
		_, err := readFile(root, rel)
		require.EqualError(t, err, rel+" is a link out of the tree")
	}
}

// Links that stay in the tree are followed, and one that leads to itself ends.
func TestOpenIn_LinksInside(t *testing.T) {
	root := t.TempDir()
	write(t, root, "dir/a.go", "package a")
	require.NoError(t, os.Symlink("../dir", filepath.Join(root, "dir", "again")))
	require.NoError(t, os.Symlink("loop", filepath.Join(root, "loop")))

	got, err := readFile(root, "dir/again/again/a.go")
	require.NoError(t, err)
	assert.Equal(t, "package a", string(got))
	_, err = readFile(root, "loop")
	require.ErrorContains(t, err, "cannot be followed")
	_, err = readFile(root, "dir/a.go/../a.go")
	assert.True(t, gone(err), "a file is no folder")
}
