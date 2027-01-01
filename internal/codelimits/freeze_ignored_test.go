package codelimits

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// locked puts a file and a folder that nobody may read below dir, and proves that.
func locked(t *testing.T, root, dir string) {
	t.Helper()
	me, err := user.Current()
	require.NoError(t, err)
	if me.Uid == "0" {
		t.Skip("root reads everything")
	}
	put(t, root, dir+"/secret.go", tooLong())
	put(t, root, dir+"/shut/a.go", tooLong())
	for _, name := range []string{dir + "/secret.go", dir + "/shut"} {
		full := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.Chmod(full, 0))
		t.Cleanup(func() { require.NoError(t, os.Chmod(full, 0o700)) }) //nolint:gosec // a test
		_, err := os.Open(full)                                         //nolint:gosec // a test
		require.ErrorIs(t, err, os.ErrPermission)
	}
}

// Ignored content is not opened, so what cannot be read of it does not matter.
func TestChecker_IgnoredContentIsNotOpened(t *testing.T) {
	for name, exclude := range map[string]func(root string){
		".gitignore": func(root string) {
			put(t, root, ".gitignore", "node_modules/\nlog_files/\n")
			commit(t, root, "ignore")
		},
		"core.excludesFile in the tree": func(root string) {
			put(t, root, "conf/excluded", "node_modules/\nlog_files/\nconf/\n")
			run(t, root, "config", "core.excludesFile", "conf/excluded")
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"a.go": "package a\n"})
			exclude(root)
			locked(t, root, "node_modules")
			locked(t, root, "log_files")

			code, out, errs := ran(t, checker(t, false), root, "HEAD")

			require.Equal(t, 0, code, out+errs)
			assert.Empty(t, out)
		})
	}
}

// An excludes file outside the tree is not read, so it hides nothing.
func TestFreeze_ExcludesOutsideTheTree(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "excluded")
	require.NoError(t, os.WriteFile(outside, []byte("new.go\n"), 0o600))
	root := repo(t, map[string]string{})
	run(t, root, "config", "core.excludesFile", outside)
	put(t, root, "new.go", "package a\n")
	seen := looked(t)

	assert.Equal(t, []string{"new.go"}, changedFiles(t, root, "main"))
	assert.NotContains(t, *seen, outside)
}

// No folder or rule file below an ignored one is opened; what is tracked there stays.
func TestFreeze_NothingBelowAnIgnoredFolderIsOpened(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "gen/\n", "web/a.js": "x\n"})
	put(t, root, "gen/tracked.go", "package gen\n")
	run(t, root, "add", "-f", "gen/tracked.go")
	put(t, root, "gen/deep/.gitignore", "!*\n")
	put(t, root, "gen/deep/b.go", "package gen\n")
	seen := looked(t)

	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)

	assert.FileExists(t, filepath.Join(dir, "gen", "tracked.go"))
	assert.NoDirExists(t, filepath.Join(dir, "gen", "deep"))
	assert.Contains(t, *seen, filepath.Join(root, "web", "a.js"), "what is looked up is recorded")
	for _, p := range *seen {
		assert.NotContains(t, p, filepath.Join(root, "gen", "deep"))
	}
}

// The rules that chose the names are the rules of the copy, whatever is edited meanwhile.
func TestFreeze_TheRulesDoNotMove(t *testing.T) {
	for name, edit := range map[string]string{"a rule removed": "", "a rule added": "gen/\nnew.go\n"} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{".gitignore": "gen/\nlate/\n"})
			put(t, root, "gen/hidden.go", "package gen\n")
			put(t, root, "new.go", "package a\n")
			edited := false
			opening = func(p string) {
				if filepath.Base(p) == "new.go" && strings.HasPrefix(p, root) && !edited {
					edited = true
					put(t, root, ".gitignore", edit)
					put(t, root, "late/hidden.go", "package late\n")
				}
			}
			t.Cleanup(func() { opening = func(string) {} })

			dir, drop, err := Freeze(root)
			require.NoError(t, err)
			t.Cleanup(drop)

			require.True(t, edited)
			kept, err := readFile(dir, ".gitignore")
			require.NoError(t, err)
			assert.Equal(t, "gen/\nlate/\n", string(kept))
			assert.FileExists(t, filepath.Join(dir, "new.go"))
			assert.NoDirExists(t, filepath.Join(dir, "gen"))
			assert.NoDirExists(t, filepath.Join(dir, "late"))

		})
	}
}

// A folder that became a link after it was judged is neither listed nor read.
func TestFreeze_AJudgedFolderThatBecomesALink(t *testing.T) {
	outside := t.TempDir()
	put(t, outside, "secret.go", "package a\n")
	for name, to := range map[string]string{"outside": outside, "into .git": ".git"} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"dir/notes.go": "package a\n"})
			looks := 0
			var seen []string
			opening = func(p string) {
				seen = append(seen, p)
				if p == filepath.Join(root, "dir") {
					if looks++; looks == 2 {
						require.NoError(t, os.RemoveAll(p))
						require.NoError(t, os.Symlink(to, p))
					}
				}
			}
			t.Cleanup(func() { opening = func(string) {} })

			_, _, err := Freeze(root)

			require.ErrorContains(t, err, "dir of the clone is a link")
			for _, p := range seen {
				assert.NotContains(t, p, "secret.go")
				assert.NotContains(t, p, filepath.Join(root, "dir")+string(filepath.Separator))
			}
		})
	}
}

// A link through ignored folders keeps the way to its end and nothing beside it.
func TestFreeze_ALinkKeepsOnlyItsWay(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "gen/\n*.tmp\n"})
	put(t, root, "gen/way/real.go", "package gen\n")
	put(t, root, "web/leaf.tmp", "x\n")
	locked(t, root, "gen/way/beside")
	require.NoError(t, os.Symlink("gen/way/real.go", filepath.Join(root, "source.go")))
	require.NoError(t, os.Symlink("web", filepath.Join(root, "app")))
	require.NoError(t, os.Symlink("web/leaf.tmp", filepath.Join(root, "leaf")))
	run(t, root, "add", "source.go", "app", "leaf")

	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)

	for _, name := range []string{"source.go", "leaf"} {
		_, err := readFile(dir, name)
		assert.NoError(t, err, name)
	}
	assert.NoDirExists(t, filepath.Join(dir, "gen", "way", "beside"))
}

// Source, list and skill links that lead through ignored folders keep their way through the
// built checker, and one that leads out of the tree is named.
func TestChecker_LinksThroughIgnoredFolders(t *testing.T) {
	root := repo(t, map[string]string{".gitignore": "gen/\n"})
	put(t, root, "gen/in/long.go", tooLong())
	put(t, root, "gen/in/list.txt", "long.go 256\n")
	put(t, root, "gen/skill/SKILL.md", "text\n")
	locked(t, root, "gen/in/beside")
	locked(t, root, "gen/skill/beside")
	for name, to := range map[string]string{"source.go": "gen/in/long.go", longFile: "../../gen/in/list.txt", filepath.Dir(skillFile): "../../../../gen/skill"} {
		full := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.Symlink(to, full))
		run(t, root, "add", name)
	}
	commit(t, root, "links")

	code, out, errs := ran(t, checker(t, false), root, "HEAD")
	require.NotEqual(t, 2, code, out+errs)

	require.NoError(t, os.Symlink("gen/in/away.go", filepath.Join(root, "escape.go")))
	require.NoError(t, os.Symlink("../../../outside.go", filepath.Join(root, "gen", "in", "away.go")))
	run(t, root, "add", "escape.go")
	code, out, errs = ran(t, checker(t, false), root, "HEAD")
	require.Equal(t, 2, code, out+errs)
	assert.Contains(t, errs, "escape.go")
}
