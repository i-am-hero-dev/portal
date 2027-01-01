package runnercli

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// The restart tests pass with any clock of the workspace, so its source is checked.
func TestSources_TheRestartFixtureControlsTheWorkspaceClock(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "gocache_pause_test.go", nil, 0)
	require.NoError(t, err)
	var clocks []string
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if typ, ok := lit.Type.(*ast.Ident); !ok || typ.Name != "Workspace" {
			return true
		}
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "Now" {
				var b bytes.Buffer
				require.NoError(t, printer.Fprint(&b, fset, kv.Value))
				clocks = append(clocks, b.String())
			}
		}
		return true
	})
	require.Equal(t, []string{"func() time.Time { return *at }"}, clocks)
}

func TestSources_NoTaskKeyInTheCommentsOfMaintain(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "maintain.go", nil, parser.ParseComments)
	require.NoError(t, err)
	require.NotEmpty(t, file.Comments)
	key := regexp.MustCompile(`\b[A-Z]{2,10}-\d+\b`)
	for _, c := range file.Comments {
		require.NotRegexp(t, key, c.Text())
	}
}
