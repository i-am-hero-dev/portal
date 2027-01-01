package codelimits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A promisor remote of the clone would run its command for a missing object. The checker
// does not have that setting.
func TestChecker_ARemoteOfTheCloneRunsNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	root := repo(t, map[string]string{"f.js": "x\n"})
	put(t, root, "f.js", "yy\n")
	commit(t, root, "change")
	blob, err := git(root, "rev-parse", "main:f.js")
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(root, ".git", "objects", blob[:2], blob[2:len(blob)-1])))
	for name, value := range map[string]string{
		"core.repositoryformatversion": "1", "extensions.partialClone": "origin", "remote.origin.promisor": "true",
		"remote.origin.url": "ssh://acme.example/repo", "core.sshCommand": "touch '" + marker + "'; false",
	} {
		run(t, root, "config", name, value)
	}

	code, out, errs := ran(t, checker(t, false), root, "main")

	require.Equal(t, 2, code, out+errs)
	assert.Empty(t, out)
	assert.NoFileExists(t, marker)
}

// A linked worktree keeps its HEAD and index apart from the commits and refs.
// A linked worktree names its git folder elsewhere: nothing of it is opened.
func TestFreeze_AWorktree(t *testing.T) {
	main := repo(t, map[string]string{"notes.go": "package a\n"})
	root := filepath.Join(t.TempDir(), "tree")
	run(t, main, "worktree", "add", "-q", "-b", "other", root)
	shut(t, filepath.Join(main, ".git"))

	_, _, err := Freeze(root)

	require.ErrorContains(t, err, ".git is a file")
}

// shut takes the rights of a folder away for the test, so that opening it fails by itself.
func shut(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.Chmod(dir, 0))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) }) //nolint:gosec // a test
}

// A kept link keeps what it leads through and to, also in an ignored folder.
func TestFreeze_KeptLinksKeepTheirTargets(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "gen/\n"})
	put(t, root, "gen/real.go", "package gen\n")
	put(t, root, "gen/skill/SKILL.md", "text\n")
	put(t, root, "gen/other.go", "package gen\n")
	for name, to := range map[string]string{
		"source.go": "hop.go", "hop.go": "gen/real.go", "skill": "gen/skill",
		"out.go": "gen/away.go", "gen/away.go": "../../outside.go",
	} {
		require.NoError(t, os.Symlink(to, filepath.Join(root, filepath.FromSlash(name))))
	}
	run(t, root, "add", "source.go", "hop.go", "skill", "out.go")

	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)

	for _, name := range []string{"source.go", "skill/SKILL.md"} {
		_, err := readFile(dir, name)
		assert.NoError(t, err, name)
	}
	_, err = readFile(dir, "out.go")
	require.ErrorContains(t, err, "out.go is a link out of the tree")
	assert.NoFileExists(t, filepath.Join(dir, "gen", "other.go"))
}

// Git never walks the tree that is checked: a folder swapped for a link while it is listed
// shows nothing of .git.
func TestFreeze_ASwapWhileListing(t *testing.T) {
	root := repo(t, map[string]string{"dir/notes.go": "package a\n"})
	seen, swapped := 0, false
	opening = func(part string) {
		// The first look says what dir is, the second opens it to list it.
		if filepath.Base(part) != "dir" {
			return
		}
		if seen++; seen != 2 {
			return
		}
		swapped = true
		require.NoError(t, os.RemoveAll(filepath.Join(root, "dir")))
		require.NoError(t, os.Symlink(".git", filepath.Join(root, "dir")))
	}
	t.Cleanup(func() { opening = func(string) {} })

	_, _, err := Freeze(root)

	require.True(t, swapped)
	require.ErrorContains(t, err, "dir of the clone is a link")
	assert.NotContains(t, err.Error(), "packed")
}
