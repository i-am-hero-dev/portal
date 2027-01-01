package codelimits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A tool list behind a link shows each of its entries, tracked or not, and nothing below.
func TestChecker_ALinkedToolList(t *testing.T) {
	list := strings.TrimSuffix(toolList, "/")
	for name, c := range map[string]struct {
		setup func(t *testing.T, root string)
		named string
	}{
		"an escape beside a tracked file": {func(t *testing.T, root string) {
			put(t, root, "gen/tools/other.txt", "x\n")
			run(t, root, "add", "-f", "gen/tools/other.txt")
			require.NoError(t, os.Symlink("../../../outside", filepath.Join(root, "gen", "tools", "escape.txt")))
		}, "escape.txt"},
		"nothing tracked, unreadable below": {func(t *testing.T, root string) {
			put(t, root, "gen/tools/a.json", "{}\n")
			locked(t, root, "gen/tools/nested")
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{".gitignore": "gen/\n"})
			c.setup(t, root)
			tie(t, root, list, "../../../gen/tools")
			commit(t, root, "link")

			code, out, errs := ran(t, checker(t, false), root, "HEAD")

			if c.named == "" {
				require.NotEqual(t, 2, code, out+errs)
				return
			}
			require.Equal(t, 2, code, out+errs)
			assert.Contains(t, errs, c.named)
		})
	}
}

// A link among the entries of a listed folder opens nothing below the folder it leads to.
func TestChecker_ADirectoryAliasInALinkedToolList(t *testing.T) {
	list := strings.TrimSuffix(toolList, "/")
	for _, to := range []string{"nested", "."} {
		for _, added := range [][]string{nil, {"gen/tools/other.txt"}, {"gen/tools/alias"}} {
			t.Run(to+" "+strings.Join(added, ""), func(t *testing.T) {
				root := repo(t, map[string]string{".gitignore": "gen/\n"})
				put(t, root, "gen/tools/other.txt", "x\n")
				locked(t, root, "gen/tools/nested")
				require.NoError(t, os.Symlink(to, filepath.Join(root, "gen", "tools", "alias")))
				for _, name := range added {
					run(t, root, "add", "-f", name)
				}
				tie(t, root, list, "../../../gen/tools")
				commit(t, root, "link")

				code, out, errs := ran(t, checker(t, false), root, "HEAD")
				require.NotEqual(t, 2, code, out+errs)

				require.NoError(t, os.Symlink("../../../outside", filepath.Join(root, "gen", "tools", "escape.txt")))
				code, out, errs = ran(t, checker(t, false), root, "HEAD")
				require.Equal(t, 2, code, out+errs)
				assert.Contains(t, errs, "escape.txt")
			})
		}
	}
}
