//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A file that git ignores is not overwritten when main begins to have it.
func TestBranchMain_IgnoredFileIsKept(t *testing.T) {
	e := newCopyEnv(t)
	e.mainMoves(".gitignore", ".env\nbuild/\n")
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	first := e.writes(folder, "work.txt", "one")
	put(t, filepath.Join(folder, ".env"), "mine")
	require.NoError(t, os.Mkdir(filepath.Join(folder, "build"), 0o700))
	put(t, filepath.Join(folder, "build", "out"), "mine")
	put(t, filepath.Join(folder, "half.txt"), "keeps the copy")
	e.ends(r, id, true)
	require.NoError(t, os.Remove(filepath.Join(folder, "half.txt")))

	run(t, e.other, "fetch", "-q", "origin")
	run(t, e.other, "checkout", "-q", "-B", "main", "origin/main")
	put(t, filepath.Join(e.other, ".env"), "main's")
	run(t, e.other, "add", "-f", ".env")
	run(t, e.other, "-c", "user.email=o@example.com", "-c", "user.name=o", "commit", "-q", "-m", "env")
	run(t, e.other, "push", "-q", "origin", "main")

	_, folder = e.starts("DEMO-1")
	require.Equal(t, first, run(t, folder, "rev-parse", "HEAD"))
	text, err := os.ReadFile(filepath.Join(folder, ".env"))
	require.NoError(t, err)
	require.Equal(t, "mine", string(text))
	require.Contains(t, e.note(folder), `it brings ".env"`)

	require.NoError(t, os.Remove(filepath.Join(folder, ".env")))
	run(t, folder, "config", "core.ignorecase", "true")
	put(t, filepath.Join(folder, ".gitignore"), ".env\n.ENV\nbuild/\n")
	put(t, filepath.Join(folder, ".ENV"), "mine") // one file with .env on a Mac's disk
	hidden, err := ignoredInTheWay(t.Context(), folder, "HEAD", copiedDefault)
	require.NoError(t, err)
	require.Equal(t, ".ENV", hidden)
	require.NoError(t, os.Remove(filepath.Join(folder, ".ENV")))
	hidden, err = ignoredInTheWay(t.Context(), folder, "HEAD", copiedDefault)
	require.NoError(t, err)
	require.Empty(t, hidden, "the other ignored files are in nobody's way")
}

// The same file, when somebody pushed to the task's own branch: the run does not
// start over it.
func TestCatchUpClone_IgnoredFileIsKept(t *testing.T) {
	e := newCopyEnv(t)
	e.mainMoves(".gitignore", ".env\n")
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.writes(folder, "work.txt", "one")
	put(t, filepath.Join(folder, ".env"), "mine")
	put(t, filepath.Join(folder, "half.txt"), "keeps the copy")
	e.ends(r, id, true)
	require.NoError(t, os.Remove(filepath.Join(folder, "half.txt")))
	e.pushesIgnored("hero/DEMO-1", ".env")

	f, err := e.pool.ws.Reg.Find(folder)
	require.NoError(t, err)
	run(t, f.Checkout, "fetch", "-q", "origin", "+refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1")
	require.Error(t, catchUpClone(t.Context(), folder, f.Checkout, "hero/DEMO-1", nil))
	require.Equal(t, "mine", filesOf(t, folder)[".env"])
}

// Somebody pushes to the branch while a conflict is open: the next agent still
// gets the folder and solves it.
func TestBranchMain_PushDuringAConflict(t *testing.T) {
	e := newCopyEnv(t)
	e.round("shared.txt", "branch")
	moved := e.mainMoves("shared.txt", "main")
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.ends(r, id, false)
	run(t, e.other, "fetch", "-q", "origin")
	run(t, e.other, "checkout", "-q", "-B", "hero/DEMO-1", "origin/hero/DEMO-1")
	e.writes(e.other, "theirs.txt", "x")
	run(t, e.other, "push", "-q", "origin", "hero/DEMO-1")
	_, folder = e.starts("DEMO-1")
	require.Equal(t, moved, run(t, folder, "rev-parse", "MERGE_HEAD"))
	require.Contains(t, e.note(folder), "there are conflicts")
}

// Below a folder that git ignores: a file of the owner is in the way also when main
// has a folder of that name, or needs the name of a folder for a file.
func TestBranchMain_FileInAnIgnoredFolderIsKept(t *testing.T) {
	for name, tt := range map[string]struct {
		mine  func(t *testing.T, build string)
		added string // what main begins to have
		named string // what the agent is told, "" when nothing is in the way
	}{
		"a file where main has a folder": {
			mine:  func(t *testing.T, build string) { put(t, filepath.Join(build, "out"), "mine") },
			added: "build/out/deep/asset", named: "build/out",
		},
		"a link where main has a folder": {
			mine: func(t *testing.T, build string) {
				put(t, filepath.Join(build, "kept"), "mine")
				require.NoError(t, os.Symlink("kept", filepath.Join(build, "out")))
			},
			added: "build/out/asset", named: "build/out",
		},
		"a folder where main has a file": {
			mine: func(t *testing.T, build string) {
				require.NoError(t, os.Mkdir(filepath.Join(build, "out"), 0o700))
				put(t, filepath.Join(build, "out", "kept"), "mine")
			},
			added: "build/out", named: "build/out",
		},
		"beside it": {
			mine:  func(t *testing.T, build string) { put(t, filepath.Join(build, "out"), "mine") },
			added: "build/other/asset",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			e.mainMoves(".gitignore", "build/\n")
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			first := e.writes(folder, "work.txt", "one")
			build := filepath.Join(folder, "build")
			require.NoError(t, os.Mkdir(build, 0o700))
			tt.mine(t, build)
			put(t, filepath.Join(folder, "half.txt"), "keeps the copy")
			e.ends(r, id, true)
			require.NoError(t, os.Remove(filepath.Join(folder, "half.txt")))
			before := filesOf(t, build)
			e.pushesIgnored("main", tt.added)

			_, folder = e.starts("DEMO-1")
			after := filesOf(t, build)
			for file, text := range before {
				require.Equal(t, text, after[file], file)
			}
			if tt.named == "" {
				require.NotEqual(t, first, run(t, folder, "rev-parse", "HEAD"), "main is merged")
				return
			}
			require.Equal(t, first, run(t, folder, "rev-parse", "HEAD"))
			require.Contains(t, e.note(folder), `it brings "`+tt.named+`"`)
		})
	}
}

// filesOf is what each file under dir holds, a link as where it points to.
func filesOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			out[name], err = os.Readlink(path)
			return err
		}
		text, err := os.ReadFile(path) //nolint:gosec // a file of the test
		out[name] = string(text)
		return err
	}))
	return out
}
