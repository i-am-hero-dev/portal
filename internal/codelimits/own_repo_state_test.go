package codelimits

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// changedFiles freezes the tree and names what differs from base.
func changedFiles(t *testing.T, root, base string) []string {
	t.Helper()
	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)
	d, err := readDiff(dir, base)
	require.NoError(t, err)
	var out []string
	for _, f := range d.files {
		out = append(out, f.path)
	}
	return out
}

// Nothing that the clone keeps beside its commits hides a change.
func TestFreeze_NoStateOfTheCloneHidesAChange(t *testing.T) {
	for name, hide := range map[string]func(t *testing.T, root string){
		"a replaced tree": func(t *testing.T, root string) {
			commit(t, root, "change")
			run(t, root, "replace", "main^{tree}", "HEAD^{tree}")
		},
		"assume-unchanged": func(t *testing.T, root string) {
			run(t, root, "update-index", "--assume-unchanged", "notes.go")
		},
		"skip-worktree": func(t *testing.T, root string) { run(t, root, "update-index", "--skip-worktree", "notes.go") },
		"a split index": func(t *testing.T, root string) { run(t, root, "update-index", "--split-index") },
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"notes.go": "package a\n"})
			put(t, root, "notes.go", "package a\n\nvar added = 1\n")
			hide(t, root)

			assert.Equal(t, []string{"notes.go"}, changedFiles(t, root, "main"))
		})
	}
}

// CI clones two commits and compares with the first parent.
func TestFreeze_AShallowClone(t *testing.T) {
	from := repo(t, map[string]string{"notes.go": "package a\n"})
	for i := range 3 {
		put(t, from, "notes.go", "package a\n\nvar n = "+strconv.Itoa(i)+"\n")
		commit(t, from, "more")
	}
	root := filepath.Join(t.TempDir(), "clone")
	run(t, from, "clone", "-q", "--depth=2", "--branch=work", "file://"+from, root)

	assert.Equal(t, []string{"notes.go"}, changedFiles(t, root, "HEAD^1"))
}

// A link to a folder that git does not ignore brings nothing ignored with it.
func TestFreeze_ALinkToAKeptFolder(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "gen/\n", "web/a.js": "x\n"})
	put(t, root, "web/gen/b.go", "package gen\n")
	require.NoError(t, os.Chmod(filepath.Join(root, "web", "gen", "b.go"), 0))
	require.NoError(t, os.Symlink("web", filepath.Join(root, "app")))
	run(t, root, "add", "app")

	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)

	assert.NoDirExists(t, filepath.Join(dir, "web", "gen"))
}

// A state file that leads out of the git folder, or never ends, is not read.
func TestFreeze_AStateFileThatIsNone(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(outside, []byte("TOKEN=abc\n"), 0o600))
	for name, make := range map[string]func(path string) error{
		"a link out": func(path string) error { return os.Symlink(outside, path) },
		"a pipe":     func(path string) error { return syscall.Mkfifo(path, 0o600) },
	} {
		root := repo(t, map[string]string{"notes.go": "package a\n"})
		for _, state := range []string{"packed-refs", "shallow", "info/exclude"} {
			path := filepath.Join(root, ".git", filepath.FromSlash(state))
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			require.NoError(t, os.RemoveAll(path))
			require.NoError(t, make(path))

			_, _, err := Freeze(root)

			require.Error(t, err, name+" "+state)
			assert.NotContains(t, err.Error(), "TOKEN", name+" "+state)
			require.NoError(t, os.Remove(path))
		}
	}
}

// A ref name of HEAD that climbs would copy the clone's settings over those of the copy.
func TestOwnRepository_AHeadThatClimbs(t *testing.T) {
	root := repo(t, map[string]string{"notes.go": "package a\n"})
	run(t, root, "config", "acme.marker", "set")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/../config\n"), 0o600))
	own := t.TempDir()

	require.NoError(t, ownRepository(root, own))

	config, err := os.ReadFile(filepath.Join(own, ".git", "config"))
	require.NoError(t, err)
	assert.NotContains(t, string(config), "marker")
}
