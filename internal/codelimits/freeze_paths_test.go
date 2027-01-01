package codelimits

import (
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tie makes a link below root and puts it into the index.
func tie(t *testing.T, root, name, to string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
	require.NoError(t, os.Symlink(to, full))
	run(t, root, "add", "-f", name)
}

// A consumer reads along its own path: a link on the way opens nothing beside it, and what
// is tracked or kept beside the file changes nothing.
func TestFreeze_APathThroughLinksKeepsItsFile(t *testing.T) {
	skillDir := path.Dir(skillFile)
	for name, c := range map[string]struct {
		setup func(t *testing.T, root string)
		read  string
	}{
		"a link on the way of a source": {func(t *testing.T, root string) {
			put(t, root, "gen/actual/real.go", "package gen\n")
			locked(t, root, "gen/actual/beside")
			require.NoError(t, os.Symlink("actual", filepath.Join(root, "gen", "alias")))
			tie(t, root, "source.go", "gen/alias/real.go")
		}, "source.go"},
		"a link on the way of a list": {func(t *testing.T, root string) {
			put(t, root, "gen/actual/list.txt", "a.go 256\n")
			locked(t, root, "gen/actual/beside")
			require.NoError(t, os.Symlink("actual", filepath.Join(root, "gen", "alias")))
			tie(t, root, longFile, "../../gen/alias/list.txt")
		}, longFile},
		"a skill folder with a tracked sibling": {func(t *testing.T, root string) {
			put(t, root, "gen/skill/SKILL.md", "text\n")
			put(t, root, "gen/skill/other", "x\n")
			run(t, root, "add", "-f", "gen/skill/other")
			tie(t, root, skillDir, "../../../../gen/skill")
		}, skillFile},
		"an ignored skill in a kept folder": {func(t *testing.T, root string) {
			put(t, root, "web/SKILL.md", "text\n")
			tie(t, root, skillDir, "../../../../web")
		}, skillFile},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{".gitignore": "gen/\nSKILL.md\n"})
			c.setup(t, root)

			dir, drop, err := Freeze(root)
			require.NoError(t, err)
			t.Cleanup(drop)

			_, err = readFile(dir, c.read)
			assert.NoError(t, err)
		})
	}
}
