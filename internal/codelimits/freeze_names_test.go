package codelimits

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A disk that folds names gives the copy one entry for two of the tree. Nothing is written
// through the one that was there first.
func TestSnapshot_ANameThatIsTakenInTheCopy(t *testing.T) {
	root, dir, outside := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, root, "a/x.txt", "x\n")
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "a"))) // as a link "A" would be
	top, err := openDir(root)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, top.Close()) })
	s := &snapshot{top: top, dir: dir, made: map[string]os.FileMode{}, origin: map[identity]identity{}}

	_, err = s.walkLink("a/x.txt")
	require.ErrorContains(t, err, "two names of the tree are one")

	left, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// The index may spell a name in another case or Unicode form than the disk has.
func TestFreeze_OtherSpellings(t *testing.T) {
	root := repo(t, map[string]string{"Foo.go": "package a\n", "Dir/x.go": "package b\n", "e\u0301.go": "package a\n"})
	for _, move := range [][2]string{{"Foo.go", "foo.go"}, {"Dir", "dir"}} {
		require.NoError(t, os.Rename(filepath.Join(root, move[0]), filepath.Join(root, move[1])))
	}
	if _, err := os.Stat(filepath.Join(root, "Foo.go")); err != nil {
		t.Skip("this disk tells the spellings apart")
	}

	dir, drop, err := Freeze(root)

	require.NoError(t, err)
	t.Cleanup(drop)
	for _, name := range []string{"Foo.go", "Dir/x.go", "\u00e9.go"} {
		text, err := readFile(dir, name)
		require.NoError(t, err, name)
		assert.Contains(t, string(text), "package", name)
	}
}

func TestFreeze_NoPlainFile(t *testing.T) {
	root := repo(t, map[string]string{})
	require.NoError(t, syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600))
	require.NoError(t, syscall.Mkfifo(filepath.Join(root, ".gitignore"), 0o600))
	t.Chdir(root) // the path of a socket has a limit, and a relative one is short
	socket, err := net.Listen("unix", "socket")
	require.NoError(t, err)
	t.Cleanup(func() { _ = socket.Close() }) //nolint:errcheck // a test

	dir, drop, err := Freeze(root)

	require.NoError(t, err)
	t.Cleanup(drop)
	assert.NoFileExists(t, filepath.Join(dir, "pipe"))
}

// A value that names no plain file of the tree hides nothing and fails nothing.
func TestFreeze_ExcludesThatCountForNothing(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "excluded")
	require.NoError(t, os.WriteFile(outside, []byte("new.go\n"), 0o600))
	for name, value := range map[string]string{
		"in .git": ".git/info/mine", "a link out": "out", "a folder": "folder", "unreadable": "shut",
		"an unknown home": "~nosuchuser/x", "a pipe": "pipe",
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{})
			put(t, root, ".git/info/mine", "new.go\n")
			put(t, root, "shut", "new.go\n")
			put(t, root, "folder/x", "x\n")
			put(t, root, "new.go", "package a\n")
			require.NoError(t, os.Symlink(outside, filepath.Join(root, "out")))
			require.NoError(t, syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600))
			if value == "shut" {
				run(t, root, "add", "shut")
				require.NoError(t, os.Chmod(filepath.Join(root, "shut"), 0))
			}
			run(t, root, "config", "core.excludesFile", value)

			code, said, errs := ran(t, checker(t, false), root, "main")

			if value == "shut" { // the tracked file itself cannot be read
				require.Equal(t, 2, code, said+errs)
				return
			}
			require.Equal(t, 0, code, said+errs)
			assert.Contains(t, changedFiles(t, root, "main"), "new.go")
		})
	}
}

// A sparse checkout keeps an ignore file in the index alone, and it still counts.
func TestFreeze_ASparseIgnoreFile(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "nm/\n"})
	run(t, root, "update-index", "--skip-worktree", ".gitignore")
	require.NoError(t, os.Remove(filepath.Join(root, ".gitignore")))
	locked(t, root, "nm")

	dir, drop, err := Freeze(root)

	require.NoError(t, err)
	t.Cleanup(drop)
	assert.NoDirExists(t, filepath.Join(dir, "nm"))
	assert.NoFileExists(t, filepath.Join(dir, ".gitignore"))
}
