package codelimits

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toolTree is a tree with a stand-in for the test of the tool list.
func toolTree(t *testing.T, test string) string {
	t.Helper()
	root := repo(t, map[string]string{"go.mod": "module acme.test/a\n\ngo 1.26\n"})
	put(t, root, "internal/mcpserver/tool_list_written_test.go", "package mcpserver\n\n"+test)
	return root
}

func TestChecker_RunsNoCodeOfTheTree(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	root := toolTree(t, "import (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestToolList(t *testing.T) {\n\t_ = os.WriteFile(`"+marker+"`, nil, 0o600)\n\tfmt.Println(\"tool-list-differs\")\n\tt.Fatal()\n}\n\nfunc TestToolList_HasEveryTool(t *testing.T) {}\n")
	put(t, root, "a.go", tooLong())
	code, out, errs := ran(t, checker(t, false), root, "main")
	require.Equal(t, 1, code, errs)
	assert.Contains(t, out, "rule: a.go")
	assert.NotContains(t, out, "MCP tools")
	assert.NoFileExists(t, marker)

	code, out, errs = ran(t, checker(t, true), root, "main")
	require.Equal(t, 1, code, errs)
	assert.Contains(t, out, "rule: the list of the MCP tools:")
	assert.FileExists(t, marker)
}

func TestChecker_ABrokenToolListTest(t *testing.T) {
	for name, test := range map[string]string{
		"does not compile": "import \"testing\"\n\nfunc TestToolList(t *testing.T) { undefined() }\n",
		"panics":           "import \"testing\"\n\nfunc TestToolList(t *testing.T) { panic(\"run make tool-list\") }\n",
		"is not there":     "",
	} {
		root := toolTree(t, test)
		put(t, root, "a.go", tooLong())
		code, out, errs := ran(t, checker(t, true), root, "main")
		require.Equal(t, 2, code, "%s: %s%s", name, out, errs)
		assert.Empty(t, out, name)
		assert.Contains(t, errs, "did not run", name)
	}
}
