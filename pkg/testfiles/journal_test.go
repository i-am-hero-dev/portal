package testfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShorten(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	root, link := filepath.Join(dir, "shop"), filepath.Join(dir, "link")
	require.NoError(t, os.Mkdir(root, 0o750))
	require.NoError(t, os.Symlink(root, link))
	there := filepath.Join(dir, "there")
	require.NoError(t, os.WriteFile(there, nil, 0o600))

	for name, c := range map[string]struct{ line, want string }{
		"a file of the module":                   {"open " + root + "/a.txt", "1"},
		"one of the module that is not there":    {"stat " + root + "/none", "1"},
		"the module by another name":             {"stat " + link + "/none", "1"},
		"a temporary file that is gone":          {"open " + dir + "/TestX1/001/a", "0"},
		"asked about, gone":                      {"stat " + dir + "/TestX1/001/a b", "0"},
		"a neighbour whose name begins the same": {"stat " + root + "-old/a", "0"},
		"outside and still there":                {"open " + there, "1"},
		"a variable":                             {"getenv HOME", "1"},
		"a variable named like nothing":          {"getenv ", "1"},
		"a relative path, twice":                 {"open testdata/a", "2"},
		"a change of the folder, twice":          {"chdir " + dir + "/TestX1", "2"},
		"a line that this program does not know": {"other thing", "2"},
		"a line without a space":                 {"broken", "2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			journal := filepath.Join(t.TempDir(), "testlog.txt")
			require.NoError(t, os.WriteFile(journal, []byte("# test log\n"+c.line+"\ngetenv FIRST\n"+c.line+"\n"), 0o600))
			require.NoError(t, shorten(journal, link))
			got, err := os.ReadFile(journal) //nolint:gosec // the test's own file
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(string(got), "# test log\n"), "Go refuses a journal without it")
			assert.True(t, strings.HasSuffix(string(got), "\n"), "and one that was cut off")
			assert.Equal(t, 1, strings.Count(string(got), "getenv FIRST\n"))
			assert.Equal(t, c.want, map[int]string{0: "0", 1: "1", 2: "2"}[strings.Count(string(got), "\n"+c.line+"\n")])
			left, err := os.ReadDir(filepath.Dir(journal))
			require.NoError(t, err)
			assert.Len(t, left, 1, "nothing beside it")
		})
	}
}

func TestShorten_AJournalThatIsNotThere(t *testing.T) {
	t.Parallel()
	require.ErrorIs(t, shorten(filepath.Join(t.TempDir(), "testlog.txt"), "/shop"), os.ErrNotExist)
}
