package codelimits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A list that is not there differs; one that cannot be read is a check that failed.
func TestStaleToolList_MissingAndUnreadable(t *testing.T) {
	bin := checker(t, true)

	root := serverTree(t, nil)
	require.NoError(t, os.RemoveAll(filepath.Join(root, toolList)))
	put(t, root, "internal/bill/bill.go", "package bill\n")
	code, out, errs := ran(t, bin, root, "main")
	require.Equal(t, 1, code, errs)
	assert.Contains(t, out, listRule)

	root = serverTree(t, map[string]string{payTool: "pay\n"})
	require.NoError(t, os.Remove(filepath.Join(root, payTool)))
	put(t, root, payTool+"/x", "a folder where a file is expected\n")
	commit(t, root, "a folder")
	run(t, root, "branch", "-f", "main")
	put(t, root, "a.go", tooLong())
	code, out, errs = ran(t, bin, root, "main")
	require.Equal(t, 2, code, out+errs)
	assert.Empty(t, out)
	assert.Contains(t, errs, "read pay.txt")
}

// A link of the list that leaves the tree ends the run, wherever it stands in the diff.
func TestStaleToolList_ALinkInTheList(t *testing.T) {
	bin := checker(t, false)
	target := filepath.Join(t.TempDir(), "x")
	link := func(t *testing.T, root, name string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(root, toolList), 0o700))
		require.NoError(t, os.Symlink(target, filepath.Join(root, toolList, name)))
	}
	for name, c := range map[string]struct {
		base   bool // the link is in the base already
		before map[string]string
		change string
	}{
		"after another change": {before: map[string]string{payTool: "pay\n"}, change: payTool},
		"in a new list":        {before: map[string]string{}},
		"unchanged":            {base: true, before: map[string]string{payTool: "pay\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, c.before)
			if c.change != "" {
				put(t, root, c.change, "other\n")
			}
			link(t, root, "zz.txt")
			if c.base {
				commit(t, root, "a link")
				run(t, root, "branch", "-f", "main")
			}

			code, out, errs := ran(t, bin, root, "main")

			require.Equal(t, 2, code, out+errs)
			assert.Empty(t, out)
			assert.Contains(t, errs, "zz.txt is a link out of the tree")
		})
	}
}
