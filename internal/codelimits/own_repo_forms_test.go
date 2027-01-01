package codelimits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The copy has the object format of the clone, whatever git would start a repository with.
func TestFreeze_ObjectFormat(t *testing.T) {
	for format, other := range map[string]string{"sha256": "sha1", "sha1": "sha256"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("GIT_DEFAULT_HASH", format)
			root := repo(t, map[string]string{"notes.go": "package a\n"})
			run(t, root, "pack-refs", "--all")
			put(t, root, "notes.go", "package a\n\nvar added = 1\n")
			commit(t, root, "change")
			t.Setenv("GIT_DEFAULT_HASH", other)

			assert.Equal(t, []string{"notes.go"}, changedFiles(t, root, "main"))
		})
	}
}

// A ref that is a link is not followed, also inside the git folder: the check says which.
func TestFreeze_ARefThatIsALink(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(outside, []byte("TOKEN=abc\n"), 0o600))
	for _, name := range []string{"HEAD", "packed-refs", "refs", "refs/heads", "refs/heads/main", "refs/heads/work"} {
		for _, where := range []string{"inside", "outside"} {
			t.Run(name+" "+where, func(t *testing.T) {
				root := repo(t, map[string]string{"notes.go": "package a\n"})
				gitDir := filepath.Join(root, ".git")
				if name == "packed-refs" {
					run(t, root, "pack-refs", "--all")
				}
				path, moved := filepath.Join(gitDir, filepath.FromSlash(name)), filepath.Join(gitDir, "moved")
				require.NoError(t, os.Rename(path, moved))
				to := outside
				if where == "inside" {
					rel, err := filepath.Rel(filepath.Dir(path), moved)
					require.NoError(t, err)
					to = rel
				}
				require.NoError(t, os.Symlink(to, path))
				var looked []string
				t.Cleanup(WatchLookups(func(p string) { looked = append(looked, p) }))

				_, _, err := Freeze(root)

				require.ErrorContains(t, err, name+" of the clone is a link")
				assert.NotContains(t, err.Error(), "TOKEN")
				assert.NotContains(t, looked, outside)
				assert.NotContains(t, looked, moved)
			})
		}
	}
}

func TestChecker_ARefThatIsALink(t *testing.T) {
	root := repo(t, map[string]string{"notes.go": "package a\n"})
	require.NoError(t, os.Symlink("main", filepath.Join(root, ".git", "refs", "heads", "alias")))

	code, out, errs := ran(t, checker(t, false), root, "main")

	require.Equal(t, 2, code, out+errs)
	assert.Empty(t, out)
	assert.Contains(t, errs, "refs/heads/alias of the clone is a link")
}

// A bracket in the path of a checkout is a letter of it, also for the shared index.
func TestFreeze_BracketsInThePath(t *testing.T) {
	for name, split := range map[string]bool{"one index": false, "a split index": true} {
		t.Run(name, func(t *testing.T) {
			from := repo(t, map[string]string{"notes.go": "package a\n"})
			root := filepath.Join(t.TempDir(), "co[1]", "tree[a-z")
			run(t, from, "clone", "-q", "--branch=work", "file://"+from, root)
			put(t, root, "notes.go", "package a\n\nvar added = 1\n")
			run(t, root, "add", "notes.go")
			if split {
				run(t, root, "update-index", "--split-index")
				shared, err := os.ReadDir(filepath.Join(root, ".git"))
				require.NoError(t, err)
				require.Contains(t, strings.Join(names(shared), " "), "sharedindex.")
			}

			assert.Equal(t, []string{"notes.go"}, changedFiles(t, root, "origin/main"))
		})
	}
}

func names(entries []os.DirEntry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
