package codelimits

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A lookup made elsewhere would not be seen by the tests that say what was never looked up.
func TestLookups_AllInOnePlace(t *testing.T) {
	banned := map[string][]string{
		"os":       {"Open", "OpenFile", "OpenRoot", "OpenInRoot", "ReadFile", "ReadDir", "Stat", "Lstat", "Readlink", "DirFS"},
		"unix":     {"Open", "Openat", "Openat2", "Readlink", "Readlinkat", "Stat", "Lstat", "Fstatat"},
		"syscall":  {"Open", "Openat", "Readlink", "Stat", "Lstat"},
		"filepath": {"Walk", "WalkDir", "EvalSymlinks", "Glob"},
	}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	driver, err := filepath.Glob("check/*.go")
	require.NoError(t, err)
	require.NotEmpty(t, driver)
	files = append(files, driver...)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "lookups.go" {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if x, named := selected(sel, ok); named {
				assert.False(t, slices.Contains(banned[x], sel.Sel.Name), "%s: %s.%s goes through lookups.go", file, x, sel.Sel.Name)
			}
			return true
		})
	}
}

func selected(sel *ast.SelectorExpr, ok bool) (string, bool) {
	if !ok {
		return "", false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	return x.Name, true
}

// looked records every path that is looked up until the test ends.
func looked(t *testing.T) *[]string {
	t.Helper()
	var seen []string
	t.Cleanup(WatchLookups(func(path string) { seen = append(seen, path) }))
	return &seen
}

func underDir(paths []string, dir string) []string {
	var out []string
	for _, p := range paths {
		if p == dir || strings.HasPrefix(p, dir+string(filepath.Separator)) {
			out = append(out, p)
		}
	}
	return out
}
