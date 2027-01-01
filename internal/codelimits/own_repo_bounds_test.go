package codelimits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func link(t *testing.T, to, name string) {
	t.Helper()
	require.NoError(t, os.RemoveAll(name))
	require.NoError(t, os.Symlink(to, name))
}

// moved puts a folder of the tree outside of it and leaves a link.
func moved(t *testing.T, name string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "moved")
	require.NoError(t, os.Rename(name, to))
	link(t, to, name)
	return to
}

// No object of the copy is read from the clone, and one that borrows objects is refused.
func TestFreeze_ObjectsStayInTheClone(t *testing.T) {
	root := repo(t, map[string]string{"f.js": "x\n"})
	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)
	assert.NoFileExists(t, filepath.Join(dir, ".git", "objects", "info", "alternates"))
	require.NoError(t, os.RemoveAll(filepath.Join(root, ".git", "objects")))
	_, err = git(dir, "cat-file", "-e", "main:f.js")
	require.NoError(t, err)

	for name, c := range map[string]struct {
		change func(t *testing.T, objects string)
		want   string
	}{
		"the folder is a link": {func(t *testing.T, o string) { moved(t, o) }, "objects is a link out of the tree"},
		"a folder in it is a link": {func(t *testing.T, o string) { moved(t, filepath.Join(o, "pack")) },
			"objects/pack of the clone is a link"},
		"an alternate": {func(t *testing.T, o string) { put(t, o, "info/alternates", "/elsewhere\n") },
			"borrows objects"},
		"an alternate in other letters": {func(t *testing.T, o string) { put(t, o, "info/Alternates", "/elsewhere\n") },
			"borrows objects"},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"f.js": "x\n"})
			c.change(t, filepath.Join(root, ".git", "objects"))
			_, _, err := Freeze(root)
			require.ErrorContains(t, err, c.want)
		})
	}
}

// A file left out by a sparse checkout is not looked up behind a link that leaves the tree.
func TestFreeze_ASkippedFileBehindALink(t *testing.T) {
	root := repo(t, map[string]string{"dir/file.go": "package dir\n"})
	run(t, root, "update-index", "--skip-worktree", "dir/file.go")
	moved(t, filepath.Join(root, "dir"))

	_, _, err := Freeze(root)

	require.ErrorContains(t, err, "dir is a link out of the tree")
}

// The tree names its git folder: only a clone with its own .git folder is taken, and no other
// one is looked into.
func TestFreeze_AGitFolderOfAnotherPlace(t *testing.T) {
	other := repo(t, map[string]string{})
	run(t, other, "worktree", "add", "-q", "-b", "w", filepath.Join(t.TempDir(), "w"))
	file := func(names string) func(t *testing.T, root string) {
		return func(t *testing.T, root string) {
			require.NoError(t, os.RemoveAll(filepath.Join(root, ".git")))
			put(t, root, ".git", "gitdir: "+names+"\n")
		}
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, root string)
		want   string
	}{
		"commondir":                  {func(t *testing.T, root string) { put(t, root, ".git/commondir", other+"/.git\n") }, "names another one in commondir"},
		"any folder":                 {file(other + "/.git"), ".git is a file"},
		"a worktree of another tree": {file(other + "/.git/worktrees/w"), ".git is a file"},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{})
			c.change(t, root)
			seen := looked(t)

			_, _, err := Freeze(root)

			require.ErrorContains(t, err, c.want)
			assert.Contains(t, *seen, filepath.Join(root, ".git"), "the look at .git is recorded")
			assert.Empty(t, underDir(*seen, other))
		})
	}
}

// A .git that is a link is not looked into where it leads.
func TestFreeze_ALinkedGitFolder(t *testing.T) {
	root := repo(t, map[string]string{})
	to := moved(t, filepath.Join(root, ".git"))
	seen := looked(t)

	_, _, err := Freeze(root)

	require.ErrorContains(t, err, ".git is a link")
	assert.Empty(t, underDir(*seen, to))
}

// A folder of refs that becomes a link while the refs are copied is refused, not listed.
func TestFreeze_ASwappedFolderOfRefs(t *testing.T) {
	root := repo(t, map[string]string{})
	run(t, root, "branch", "team/one")
	outside := t.TempDir()
	put(t, outside, "secret", "outside\n")
	swapped := false
	opening = func(name string) {
		if filepath.Base(name) == "team" && !swapped {
			swapped = true
			link(t, outside, filepath.Join(root, ".git", "refs", "heads", "team"))
		}
	}
	t.Cleanup(func() { opening = func(string) {} })

	_, _, err := Freeze(root)

	require.True(t, swapped)
	require.ErrorContains(t, err, "refs/heads/team of the clone is a link")
}

// core.worktree of the checkout does not move what the checker compares.
func TestChanges_AWorkTreeSetting(t *testing.T) {
	root := repo(t, map[string]string{"f.js": "x\n"})
	run(t, root, "config", "core.worktree", t.TempDir())
	put(t, root, "g.js", "new\n")

	d, err := readDiff(root, "main")

	require.NoError(t, err)
	require.Len(t, d.files, 1)
	assert.Equal(t, "g.js", d.files[0].path)
}

// A name of the copy that is taken, as on a disk that folds names, is not written through.
func TestFreeze_ATakenNameOfTheCopy(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	require.NoError(t, os.WriteFile(target, []byte("kept"), 0o600))
	name := filepath.Join(t.TempDir(), "a")
	require.NoError(t, os.Symlink(target, name))

	require.ErrorIs(t, placeholder(name), os.ErrExist)

	kept, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "kept", string(kept))
}

// An entry of the tool list that leaves the tree ends the run, changed or not.
func TestChanges_AnEntryOfTheToolListThatLeaves(t *testing.T) {
	root := repo(t, map[string]string{toolList + "pay.txt": "pay\n"})
	require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "x"), filepath.Join(root, toolList, "old.txt")))
	commit(t, root, "a link")

	_, err := Changes(root, "main")

	require.ErrorContains(t, err, "old.txt is a link out of the tree")
}

// An entry of the tool list that becomes a link out while it is opened is not read.
func TestReadConfined_ASwappedEntry(t *testing.T) {
	root := repo(t, map[string]string{toolList + "pay.txt": "pay\n"})
	outside := t.TempDir()
	put(t, outside, "secret", "outside\n")
	opening = func(name string) {
		if filepath.Base(name) == "pay.txt" {
			entry := filepath.Join(root, filepath.FromSlash(toolList), "pay.txt")
			require.NoError(t, os.Remove(entry))
			require.NoError(t, os.Symlink(filepath.Join(outside, "secret"), entry))
		}
	}
	t.Cleanup(func() { opening = func(string) {} })

	raw, err := ReadConfined(root, toolList+"pay.txt")

	require.ErrorContains(t, err, "is a link out of the tree")
	assert.Empty(t, raw)
}
