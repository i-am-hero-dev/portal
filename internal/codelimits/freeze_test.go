package codelimits

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The diff of git is read from the copy: a swap in the tree after it changes nothing.
func TestFreeze_GitReadsTheCopy(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=alice", "-c", "user.email=alice@example.com"}, args...)...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	write(t, root, "dir/notes.go", "package a\n")
	write(t, root, "run.sh", "true\n")
	require.NoError(t, os.Chmod(filepath.Join(root, "run.sh"), 0o700))
	require.NoError(t, os.Symlink("notes.go", filepath.Join(root, "dir", "same.go")))
	run("init", "-q", "-b", "main")
	run("add", "-A")
	run("commit", "-q", "-m", "start")
	write(t, root, "dir/notes.go", "package a\n\nvar added = 1\n")
	write(t, root, "fresh.go", "package fresh\n")

	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)
	require.NoError(t, os.RemoveAll(filepath.Join(root, "dir", "notes.go")))
	require.NoError(t, os.Symlink("../.git/config", filepath.Join(root, "dir", "notes.go")))

	d, err := readDiff(dir, "main")
	require.NoError(t, err)
	require.Len(t, d.files, 2, "the mode of run.sh and the link are as they were")
	assert.Equal(t, []line{{"", 2}, {"var added = 1", 3}}, d.file("dir/notes.go").added)
	assert.NotNil(t, d.file("fresh.go"))
	drop()
	assert.NoDirExists(t, dir)
}

// A tree that the clone's settings name is none of the checker's business.
func TestFreeze_GitStaysInTheCopy(t *testing.T) {
	other := t.TempDir()
	root := repo(t, map[string]string{"notes.go": "package a\n"})
	for _, named := range []string{root, other} {
		run(t, root, "config", "core.worktree", named)
		dir, drop, err := Freeze(root)
		require.NoError(t, err)
		t.Cleanup(drop)
		put(t, named, "notes.go", "package a\n\nvar later = 1\n")
		put(t, named, "later.go", "package later\n")

		d, err := readDiff(dir, "main")

		require.NoError(t, err)
		assert.Empty(t, d.files, named)
		require.NoError(t, os.Remove(filepath.Join(named, "later.go")))
		put(t, root, "notes.go", "package a\n")
	}
}

// What git ignores is not opened, so it may be unreadable.
func TestFreeze_LeavesOutWhatGitIgnores(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "node_modules/\nlog_files/\n*.secret\n"})
	put(t, root, "node_modules/x/index.js", "1\n")
	put(t, root, "log_files/run.log", "1\n")
	put(t, root, "a.secret", "1\n")
	put(t, root, "web/node_modules/kept.js", "1\n")
	run(t, root, "add", "-f", "web/node_modules/kept.js")
	run(t, root, "commit", "-q", "-m", "kept")
	for _, name := range []string{"node_modules/x/index.js", "log_files", "a.secret"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.Chmod(path, 0))
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) }) //nolint:errcheck // so that it can be removed
	}

	dir, drop, err := Freeze(root)

	require.NoError(t, err)
	t.Cleanup(drop)
	assert.NoDirExists(t, filepath.Join(dir, "node_modules"))
	assert.NoDirExists(t, filepath.Join(dir, "log_files"))
	assert.NoFileExists(t, filepath.Join(dir, "a.secret"))
	assert.FileExists(t, filepath.Join(dir, "web", "node_modules", "kept.js"), "tracked")
	d, err := readDiff(dir, "HEAD")
	require.NoError(t, err)
	assert.Empty(t, d.files)
}
