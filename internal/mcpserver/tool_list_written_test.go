package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/codelimits"
)

const (
	writtenToolsDir = "testdata/tools"
	// instructionsFile is no name of a tool: those have no capital letter.
	instructionsFile = "INSTRUCTIONS.txt"
)

// TestToolList keeps what agents see of each tool in a file, a line for each field, as the
// server answers it. So a change of it shows in the diff of the commit, wherever it came
// from, and the check of internal/codelimits asks for the skill beside it.
func TestToolList(t *testing.T) {
	var wrong []string
	// Registered first, so it runs last: only a test that nothing else failed says that the
	// list differs. The checker takes that line, and no other failure, for a finding.
	t.Cleanup(func() {
		if len(wrong) > 0 && !t.Failed() {
			fmt.Println(codelimits.ToolListDiffers)
			t.Errorf("what agents see of the tools is not what internal/mcpserver/%s says: run make tool-list and commit it. Differs: %q", writtenToolsDir, wrong)
		}
	})
	want := toolListFiles(t)
	if os.Getenv("WRITE_TOOL_LIST") != "" {
		require.NoError(t, os.RemoveAll(writtenToolsDir))
		require.NoError(t, os.MkdirAll(writtenToolsDir, 0o750))
		for name, text := range want {
			require.NoError(t, os.WriteFile(filepath.Join(writtenToolsDir, name), []byte(text), 0o600))
		}
	}
	differs, err := codelimits.ListDiffers("../..", want)
	require.NoError(t, err) // no finding: the list could not be compared
	wrong = differs
}

// TestToolList_HasEveryTool: a tool that the server of the tests does not offer would
// change unseen.
func TestToolList_HasEveryTool(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	calls := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 3 {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "addTool" {
				calls++
			}
			return true
		})
	}
	require.Len(t, toolListFiles(t), calls+1, "a file for each addTool call and one for the instructions: does toolListFiles offer the new tool? Then run make tool-list")
}

func toolListFiles(t *testing.T) map[string]string {
	t.Helper()
	srv := fullServer(t).WithTaskReader(BuildTaskReader(t))
	ct, st := mcp.NewInMemoryTransports()
	// Only the project manager's key sees all of them.
	manager := &model.Token{Role: model.KeyProjectManager, Scopes: model.RoleScopes(model.KeyProjectManager)}
	ctx := tokenhandlers.WithToken(context.Background(), manager)
	ss, err := srv.mcp.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, ss.Close()) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, cs.Close()) }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, res.NextCursor)

	files := map[string]string{instructionsFile: cs.InitializeResult().Instructions + "\n"}
	outputs := map[string]string{} // many tools answer with the same: only the first writes it
	slices.SortFunc(res.Tools, func(a, b *mcp.Tool) int { return strings.Compare(a.Name, b.Name) })
	for _, tl := range res.Tools {
		var b strings.Builder
		fmt.Fprintf(&b, "%s\n\n%s\n", tl.Name, tl.Description)
		if tl.Annotations != nil {
			fmt.Fprintf(&b, "\nannotations %s\n", compact(t, tl.Annotations))
		}
		b.WriteString("\n" + schemaLines(t, "input", tl.InputSchema))
		if tl.OutputSchema != nil {
			out := schemaLines(t, "output", tl.OutputSchema)
			if first, ok := outputs[out]; ok {
				out = "output as " + first + "\n"
			} else {
				outputs[out] = tl.Name
			}
			b.WriteString("\n" + out)
		}
		files[tl.Name+".txt"] = b.String()
	}
	return files
}

func compact(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	require.NoError(t, enc.Encode(v))
	return strings.TrimSpace(b.String())
}

// schemaLines writes a schema with a line for each field: its path and all that the schema
// says about it.
func schemaLines(t *testing.T, name string, schema any) string {
	t.Helper()
	var plain any
	require.NoError(t, json.Unmarshal([]byte(compact(t, schema)), &plain))
	var b strings.Builder
	var write func(at string, v any)
	write = func(at string, v any) {
		m, ok := v.(map[string]any)
		if !ok {
			fmt.Fprintf(&b, "%s %s\n", at, compact(t, v))
			return
		}
		own := maps.Clone(m)
		fields, hasFields := m["properties"].(map[string]any)
		if hasFields {
			delete(own, "properties")
		}
		items, hasItems := m["items"]
		if hasItems {
			delete(own, "items")
		}
		fmt.Fprintf(&b, "%s %s\n", at, compact(t, own))
		if hasItems {
			write(at+"[]", items)
		}
		for _, f := range slices.Sorted(maps.Keys(fields)) {
			write(at+"."+f, fields[f])
		}
	}
	write(name, plain)
	return b.String()
}
