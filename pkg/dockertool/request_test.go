package dockertool

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// app.Test(req) alone gives up after 1 s, which a busy machine does not keep.
func TestRequestLimit_EveryAppTestNamesOne(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"internal", "pkg", "cmd"} {
		require.NoError(t, filepath.WalkDir(filepath.Join("..", "..", dir), func(path string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return err
			}
			if ast.IsGenerated(file) { // a mockery constructor calls mock.Test(t)
				return nil
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				if fun, ok := call.Fun.(*ast.SelectorExpr); ok && fun.Sel.Name == "Test" {
					t.Errorf("%s: pass dockertool.RequestLimit, app.Test alone gives up after 1 s", fset.Position(call.Pos()))
				}
				return true
			})
			return nil
		}))
	}
}
