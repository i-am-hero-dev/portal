package codelimits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// standIn compares as the test of the server does, by the same code. A file swap in the tree
// turns an entry into a link right before that, and every path it looks up goes to a file.
const standIn = `package mcpserver

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"iamhero.dev/internal/codelimits"
)

func TestToolList(t *testing.T) {
	var seen []string
	if to, err := os.ReadFile("../../swap"); err == nil {
		_ = os.Remove("testdata/tools/pay.txt")
		_ = os.Symlink(strings.TrimSpace(string(to)), "testdata/tools/pay.txt")
		defer codelimits.WatchLookups(func(p string) { seen = append(seen, p) })()
		defer func() { _ = os.WriteFile("../../seen", []byte(strings.Join(seen, "\n")), 0o600) }()
	}
	wrong, err := codelimits.ListDiffers("../..", map[string]string{"pay.txt": "pay\n"})
	if err != nil {
		t.Fatal(err)
	}
	if len(wrong) > 0 {
		fmt.Println(codelimits.ToolListDiffers)
		t.Fatalf("Differs: %q", wrong)
	}
}

func TestToolList_HasEveryTool(t *testing.T) {}
`

// serverTree is a tree whose server compares its tool list with {"pay.txt": "pay\n"}.
func serverTree(t *testing.T, more map[string]string) string {
	t.Helper()
	files := map[string]string{"internal/mcpserver/tool_list_written_test.go": standIn, payTool: "pay\n"}
	own, err := filepath.Glob("*.go")
	require.NoError(t, err)
	own = append(own, "../../go.mod", "../../go.sum")
	for _, name := range own {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		text, err := os.ReadFile(name)
		require.NoError(t, err)
		to := "internal/codelimits/" + name
		if base, ok := strings.CutPrefix(name, "../../"); ok {
			to = base
		}
		files[to] = string(text)
	}
	for name, text := range more {
		files[name] = text
	}
	return repo(t, files)
}
