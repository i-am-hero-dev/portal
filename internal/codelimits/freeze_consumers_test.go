package codelimits

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only what a consumer reads is taken: also through a tracked alias, a list folder that is a
// link and a link that stands where the index has a folder.
func TestFreeze_ATrackedPathOpensNoSibling(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(t *testing.T, root string)
		read  string
	}{
		"a tracked alias": {func(t *testing.T, root string) {
			put(t, root, "gen/actual/real.go", "package gen\n")
			locked(t, root, "gen/actual/beside")
			tie(t, root, "gen/alias", "actual")
			tie(t, root, "source.go", "gen/alias/real.go")
		}, "source.go"},
		"a link above the tool list": {func(t *testing.T, root string) {
			put(t, root, "gen/td/tools/a.json", "{}\n")
			locked(t, root, "gen/td/beside")
			tie(t, root, path.Dir(strings.TrimSuffix(toolList, "/")), "../../gen/td")
		}, toolList + "a.json"},
		"a replaced server folder": {func(t *testing.T, root string) {
			put(t, root, serverDir+"/a.go", "package a\n")
			run(t, root, "add", serverDir)
			put(t, root, "gen/srv/a.go", "package a\n")
			locked(t, root, "gen/srv/beside")
			full := filepath.Join(root, filepath.FromSlash(serverDir))
			require.NoError(t, os.RemoveAll(full))
			require.NoError(t, os.Symlink("../gen/srv", full))
		}, serverDir + "/a.go"},
		"the folder of a list": {func(t *testing.T, root string) {
			put(t, root, "gen/lists/"+path.Base(longFile), "a.go 256\n")
			locked(t, root, "gen/lists/beside")
			tie(t, root, path.Dir(longFile), "../gen/lists")
		}, longFile},
		"a replaced folder, ignored target": {func(t *testing.T, root string) {
			replaced(t, root, "gen/src")
			locked(t, root, "gen/src/beside")
		}, "src/a.go"},
		"a replaced folder, ignored file in a kept one": {func(t *testing.T, root string) {
			replaced(t, root, "web")
		}, "src/a.go"},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{".gitignore": "gen/\nweb/a.go\n"})
			c.setup(t, root)

			dir, drop, err := Freeze(root)
			require.NoError(t, err)
			t.Cleanup(drop)

			_, err = readFile(dir, c.read)
			assert.NoError(t, err)
		})
	}
}

// replaced tracks src/a.go and then puts a link to target where src was.
func replaced(t *testing.T, root, target string) {
	t.Helper()
	put(t, root, "src/a.go", "package a\n")
	run(t, root, "add", "src/a.go")
	put(t, root, target+"/a.go", "package a\n")
	require.NoError(t, os.RemoveAll(filepath.Join(root, "src")))
	require.NoError(t, os.Symlink(target, filepath.Join(root, "src")))
}

// An ignored input that no kept link asks for stays out, also when it comes late.
func TestFreeze_ExcludedFixedInputsStayOut(t *testing.T) {
	inputs := []string{skillFile, longFile}
	for name, make := range map[string]func(t *testing.T, root, input string){
		"unreadable": func(t *testing.T, root, input string) {
			put(t, root, input, "text\n")
			require.NoError(t, os.Chmod(filepath.Join(root, filepath.FromSlash(input)), 0))
		},
		"a link out": func(t *testing.T, root, input string) {
			full := filepath.Join(root, filepath.FromSlash(input))
			require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
			require.NoError(t, os.Symlink("/nowhere", full))
		},
		"late": nil,
		"behind an ignored link": func(t *testing.T, root, input string) {
			put(t, root, "gen/p/"+input, "text\n")
			require.NoError(t, os.Chmod(filepath.Join(root, "gen/p", filepath.FromSlash(input)), 0))
			top, _, _ := strings.Cut(input, "/")
			full := filepath.Join(root, top)
			if _, err := os.Lstat(full); err == nil {
				return
			}
			require.NoError(t, os.Symlink("gen/p/"+top, full))
			tie(t, root, "via-"+top, top+"/none")
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{".gitignore": "gen/\nplugin\ninternal\nlong_files.txt\n", "a.go": "package a\n"})
			for _, input := range inputs {
				if make != nil {
					make(t, root, input)
				}
			}
			if make == nil {
				opening = func(p string) {
					if p == filepath.Join(root, "a.go") {
						opening = func(string) {}
						for _, input := range inputs {
							put(t, root, input, "text\n")
						}
					}
				}
				t.Cleanup(func() { opening = func(string) {} })
			}

			dir, drop, err := Freeze(root)
			require.NoError(t, err)
			t.Cleanup(drop)

			for _, input := range inputs {
				assert.NoFileExists(t, filepath.Join(dir, filepath.FromSlash(input)))
			}
		})
	}
}
