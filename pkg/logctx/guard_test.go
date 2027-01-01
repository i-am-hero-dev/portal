package logctx_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// notRequests are the packages under internal/ that no hub request runs: the
// runner and hook on a person's machine, the vault file server (a program of its
// own) and seeding.
var notRequests = []string{"runnercli", "hookcli", "seed", "clisetup", "logincli", "browsercheck", "sessionrelay", "vaultfiles"}

// wiring builds the hub at boot: its plain functions get the context of the
// start, so only its methods and handler closures are checked.
const wiring = "apps"

var (
	logLevels = []string{"Debug", "Info", "Warn", "Error"}
	loggerRE  = regexp.MustCompile(`(?i)(^|\.)(log|logger|lg|reqlog)(\(\))?$`)
	tracedRE  = regexp.MustCompile(`^(logctx\.L|tlog)\(`)
	ctxTypes  = []string{"context.Context", "fiber.Ctx", "*http.Request"}
)

// TestRequestPathLogsThroughL reads the source: a log line in a function that
// is given a context (or a request) must go through logctx.L, or it has no
// trace_id. It knows a logger by its name, so call it log or logger.
func TestRequestPathLogsThroughL(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		pkg, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if slices.Contains(notRequests, pkg) {
			return nil
		}
		src, err := os.ReadFile(path) //nolint:gosec // a source file of this repo
		if err != nil {
			return err
		}
		files++
		for _, line := range untraced(t, path, src, pkg == wiring) {
			t.Errorf("%s: use logctx.L(ctx, log)", line)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, files, 100, "the walk found the sources")
}

// untraced lists the log calls of a file that have a context and do not use
// it. With boot the context a plain function is given does not count.
func untraced(t *testing.T, name string, src []byte, boot bool) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, 0)
	require.NoError(t, err)
	var out []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		traced := tracedLoggers(fn.Body)
		// stack holds, for each node above the current one, whether a context
		// is in reach there.
		stack := []bool{takesCtx(fn.Type) && (!boot || fn.Recv != nil)}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			has := stack[len(stack)-1]
			if lit, is := n.(*ast.FuncLit); is {
				has = has || takesCtx(lit.Type)
			}
			stack = append(stack, has)
			call, is := n.(*ast.CallExpr)
			if !is || !has {
				return true
			}
			sel, is := call.Fun.(*ast.SelectorExpr)
			if !is || !slices.Contains(logLevels, sel.Sel.Name) {
				return true
			}
			recv := types.ExprString(sel.X)
			if loggerRE.MatchString(recv) && !tracedRE.MatchString(recv) && !traced[recv] {
				out = append(out, fmt.Sprintf("%s: %s.%s", fset.Position(call.Pos()), recv, sel.Sel.Name))
			}
			return true
		})
	}
	return out
}

func takesCtx(fn *ast.FuncType) bool {
	return slices.ContainsFunc(fn.Params.List, func(f *ast.Field) bool {
		return slices.Contains(ctxTypes, types.ExprString(f.Type))
	})
}

// tracedLoggers are the local loggers built by logctx.L.
func tracedLoggers(body *ast.BlockStmt) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == 1 && len(a.Rhs) == 1 && tracedRE.MatchString(types.ExprString(a.Rhs[0])) {
			out[types.ExprString(a.Lhs[0])] = true
		}
		return true
	})
	return out
}

func TestUntraced(t *testing.T) {
	const head = "package x\nfunc (s *S) f(ctx context.Context) {\n"
	for name, c := range map[string]struct {
		src  string
		want int
	}{
		"plain":             {head + `s.log.Info("a") }`, 1},
		"with fields":       {head + `s.cfg.Logger.Warn("a", zap.Int("n", 1)) }`, 1},
		"in a closure":      {head + `go func() { s.log.Info("a") }() }`, 1},
		"through L":         {head + `logctx.L(ctx, s.log).Info("a") }`, 0},
		"local through L":   {head + `log := logctx.L(ctx, s.log).With(x); log.Info("a") }`, 0},
		"local without L":   {head + `log := s.log.With(x); log.Info("a") }`, 1},
		"not a logger":      {head + `s.flash.Error("a") }`, 0},
		"no context":        {"package x\nfunc f(log *zap.Logger) { log.Info(\"a\") }", 0},
		"handler closure":   {"package x\nfunc f(log *zap.Logger) fiber.Handler { return func(c fiber.Ctx) error { log.Info(\"a\"); return nil } }", 1},
		"after the closure": {"package x\nfunc f(log *zap.Logger) { g(func(c fiber.Ctx) {}); log.Info(\"a\") }", 0},
		"net/http handler":  {"package x\nfunc f(w http.ResponseWriter, r *http.Request) { log.Info(\"a\") }", 1},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Len(t, untraced(t, "x.go", []byte(c.src), false), c.want)
		})
	}
}

func TestUntraced_BootFunctions(t *testing.T) {
	const line = `(ctx context.Context) { log.Info("a") }`
	assert.Empty(t, untraced(t, "x.go", []byte("package x\nfunc wire"+line), true))
	assert.Len(t, untraced(t, "x.go", []byte("package x\nfunc (d *dir) Members"+line), true), 1)
}
