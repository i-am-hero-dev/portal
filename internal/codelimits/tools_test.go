package codelimits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const listRule = "rule: the list of the MCP tools:"

// The tests of the server open the list below Go's test cache, which would replay a pass.
func TestStaleToolList_NoCachedPass(t *testing.T) {
	bin := checker(t, true)
	for name, change := range map[string]func(t *testing.T, root string){
		"an edit":     func(t *testing.T, root string) { put(t, root, payTool, "other\n") },
		"an addition": func(t *testing.T, root string) { put(t, root, toolList+"new.txt", "new\n") },
		"a deletion": func(t *testing.T, root string) {
			require.NoError(t, os.Remove(filepath.Join(root, payTool)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := serverTree(t, nil)
			put(t, root, "internal/bill/bill.go", "package bill\n")
			code, out, errs := ran(t, bin, root, "main")
			require.Equal(t, 0, code, out+errs)

			change(t, root)
			code, out, errs = ran(t, bin, root, "main")

			require.Equal(t, 1, code, errs)
			assert.Contains(t, out, listRule)
		})
	}
}

// An entry that becomes a link out after the checker vetted it is not read.
func TestStaleToolList_ASwappedEntry(t *testing.T) {
	outside := t.TempDir()
	put(t, outside, "secret", "pay\n")
	root := serverTree(t, nil)
	put(t, root, "internal/bill/bill.go", "package bill\n")
	put(t, root, "swap", filepath.Join(outside, "secret")+"\n")

	code, out, errs := ran(t, checker(t, true), root, "main")

	require.Equal(t, 2, code, out+errs)
	assert.Empty(t, out)
	assert.Contains(t, errs, "pay.txt is a link out of the tree")
	seen, err := os.ReadFile(filepath.Join(root, "seen"))
	require.NoError(t, err)
	paths := strings.Split(string(seen), "\n")
	assert.Contains(t, paths, "../../internal", "a lookup inside the tree is recorded")
	assert.Empty(t, underDir(paths, outside))
}

// Nothing that can change a tool: the tests do not run.
func TestStaleToolList_NothingToCompare(t *testing.T) {
	root := serverTree(t, nil)
	put(t, root, payTool, "other\n")
	put(t, root, payTool, "pay\n")
	put(t, root, "a.md", "x\n")

	found, err := StaleToolList(root, "main")

	require.NoError(t, err)
	assert.Empty(t, found)
}
