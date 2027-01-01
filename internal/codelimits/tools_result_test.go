package codelimits

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	differs  = "func TestToolList(t *testing.T) {\n\tfmt.Println(\"tool-list-differs\")\n\tt.Fatal(\"run make tool-list\\npanic: not one\")\n}\n"
	passes   = "func TestToolList(t *testing.T) {}\n"
	everyOne = "func TestToolList_HasEveryTool(t *testing.T) {}\n"
)

// Only a comparison that both tests and the package ended says something about the list.
func TestStaleToolList_OnlyACompletedComparison(t *testing.T) {
	bin := checker(t, true)
	for name, c := range map[string]struct {
		test string // "" for a server without the test file
		code int
	}{
		"both pass":                {passes + everyOne, 0},
		"it differs":               {differs + everyOne, 1},
		"the test file is deleted": {"", 2},
		"no comparison":            {everyOne, 2},
		"no test of every tool":    {passes, 2},
		"differs, the other gone":  {differs, 2},
		"the comparison skips":     {"func TestToolList(t *testing.T) { t.Skip() }\n" + everyOne, 2},
		"the other skips":          {passes + "func TestToolList_HasEveryTool(t *testing.T) { t.Skip() }\n", 2},
		"longer names only":        {"func TestToolListX(t *testing.T) {}\nfunc TestToolList_HasEveryToolX(t *testing.T) {}\n", 2},
		"differs, the other fails": {differs + "func TestToolList_HasEveryTool(t *testing.T) { t.Fatal() }\n", 2},
		"differs, then the package fails": {differs + everyOne +
			"func TestMain(m *testing.M) {\n\tm.Run()\n\tfmt.Println(\"cleanup failed\")\n\tos.Exit(1)\n}\n", 2},
		"the setup fails": {differs + everyOne + "func TestMain(m *testing.M) { os.Exit(1) }\n", 2},
		"only the words":  {"func TestToolList(t *testing.T) { t.Fatal(\"run make tool-list\") }\n" + everyOne, 2},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"go.mod": "module acme.test/a\n\ngo 1.26\n", "internal/mcpserver/server.go": "package mcpserver\n"}
			if c.test != "" {
				files["internal/mcpserver/tool_list_written_test.go"] = "package mcpserver\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nvar _, _ = fmt.Sprint, os.Exit\n\n" + c.test
			}
			root := repo(t, files)
			put(t, root, "internal/bill/bill.go", "package bill\n")
			if c.code == 2 {
				put(t, root, "a.go", tooLong()) // a finding that an incomplete run does not print
			}

			code, out, errs := ran(t, bin, root, "main")

			require.Equal(t, c.code, code, out+errs)
			switch c.code {
			case 1:
				assert.Contains(t, out, listRule)
			default:
				assert.Empty(t, out)
			}
		})
	}
}

// A tree without the server has no list to compare.
func TestStaleToolList_NoServer(t *testing.T) {
	root := repo(t, map[string]string{"go.mod": "module acme.test/a\n\ngo 1.26\n"})
	put(t, root, "a.go", "package a\n")

	found, err := StaleToolList(root, "main")

	require.NoError(t, err)
	assert.Empty(t, found)
}
