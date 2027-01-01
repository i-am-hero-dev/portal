package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	embedtemporal "iamhero.dev/internal/embedding/temporal"
	"iamhero.dev/pkg/temporaltest"
)

// histories holds the recorded runs, <workflow>--<case>.json.
const histories = "testdata/histories"

// A deploy replaces the waiter while workflows run. Every stored history has to
// go through the code as it is now, or those workflows get stuck.
func TestReplay_StoredHistories(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(histories, "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, temporaltest.Replay(registerWorkflows, file))
			history, lerr := temporaltest.Load(file)
			require.NoError(t, lerr)
			require.True(t, strings.HasPrefix(name, temporaltest.WorkflowOf(history)+"--"), "the file is named after the workflow")
		})
	}
}

// An activity that a running workflow has scheduled, or tries again, has to find
// its name on the new waiter.
func TestReplay_RecordedActivitiesStayRegistered(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(histories, "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		orphans, oerr := temporaltest.Orphans(registerWorkflows, file)
		require.NoError(t, oerr)
		require.Empty(t, orphans, `%s: the waiter no longer registers these activities under the names that running
workflows have scheduled. Keep the old name registered beside the new one, and
put the call of the new one behind workflow.GetVersion.`, file)
	}
}

// Changes each recorded step of each history in turn: the replay sees them all.
func TestReplay_ComparesEveryStep(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(histories, "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			t.Parallel()
			unnoticed, uerr := temporaltest.Unnoticed(registerWorkflows, file)
			require.NoError(t, uerr)
			require.Empty(t, unnoticed, "steps that could change without a red test")
		})
	}
}

// A workflow without a history would not be replayed by the test above.
func TestReplay_EveryWorkflowHasAHistory(t *testing.T) {
	for _, name := range registered().Names {
		files, err := filepath.Glob(filepath.Join(histories, name+"--*.json"))
		require.NoError(t, err)
		require.NotEmpty(t, files, `no history of the workflow %q.
Add a case to historyCases, run "make record-histories" and commit the new file.
How: .claude/skills/temporal/SKILL.md, "Changing a workflow that may be running".`, name)
	}
}

// Finds each registration in the code, so that a new workflow cannot be
// forgotten in registerWorkflows.
func TestReplay_EveryRegistrationIsListed(t *testing.T) {
	listed := registered().Sites
	var calls int
	for _, dir := range []string{"cmd", "internal"} {
		require.NoError(t, filepath.WalkDir("../../"+dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			for _, line := range registrations(t, path) {
				calls++
				site := strings.TrimPrefix(filepath.ToSlash(path), "../../") + ":" + strconv.Itoa(line)
				// What comes before the path in the repo depends on -trimpath.
				known := slices.ContainsFunc(listed, func(s string) bool { return strings.HasSuffix(s, "/"+site) })
				require.True(t, known, "the workflow registered at %s is missing in registerWorkflows of cmd/waiter/replay_register_test.go", site)
			}
			return nil
		}))
	}
	require.Greater(t, calls, 40, "the search still finds the registrations")
}

// The list above stands for what the waiter does, so both have the same Register
// calls. A workflow that the waiter no longer registers leaves its running ones
// stuck.
func TestReplay_TheWaiterRegistersTheList(t *testing.T) {
	waiter := map[string]bool{}
	sources, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, path := range sources {
		if !strings.HasSuffix(path, "_test.go") {
			registerCalls(t, path, "", waiter)
		}
	}
	listed := map[string]bool{}
	registerCalls(t, "replay_register_test.go", "registerWorkflows", listed)
	require.Greater(t, len(listed), 40, "the search still finds the calls")
	for name := range waiter {
		// A function of the waiter itself is a wrapper, the calls in it are looked at.
		require.True(t, listed[name] || strings.HasPrefix(name, "."), "the waiter registers %s: add it to registerWorkflows", name)
	}
	for name := range listed {
		require.True(t, waiter[name], "the waiter does not register %s any more, workflows that run would get stuck", name)
	}
}

// registerCalls adds what a file (or one function of it) registers to found, as
// "import/path.Name": the Register functions of other packages, and the types
// whose Register method is called. NewType stands for its Type.
func registerCalls(t *testing.T, path, function string, found map[string]bool) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	require.NoError(t, err)
	imports := map[string]string{}
	for _, i := range f.Imports {
		full := strings.Trim(i.Path.Value, `"`)
		name := full[strings.LastIndex(full, "/")+1:]
		if i.Name != nil {
			name = i.Name.Name
		}
		imports[name] = full
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || function != "" && fn.Name.Name != function {
			continue
		}
		made := map[string]string{} // variables by what they were made from
		var nameOf func(e ast.Expr) string
		nameOf = func(e ast.Expr) string {
			switch e := e.(type) {
			case *ast.ParenExpr:
				return nameOf(e.X)
			case *ast.UnaryExpr:
				return nameOf(e.X)
			case *ast.CompositeLit:
				return nameOf(e.Type)
			case *ast.CallExpr:
				return nameOf(e.Fun)
			case *ast.Ident:
				if from := made[e.Name]; from != "" {
					return from
				}
				return "." + e.Name
			case *ast.SelectorExpr:
				if pkg, isPkg := e.X.(*ast.Ident); isPkg && imports[pkg.Name] != "" {
					return imports[pkg.Name] + "." + strings.TrimPrefix(e.Sel.Name, "New")
				}
			}
			return ""
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if v, isVar := n.Lhs[0].(*ast.Ident); isVar {
					made[v.Name] = nameOf(n.Rhs[0])
				}
			case *ast.CallExpr:
				name := nameOf(n.Fun)
				last := name[strings.LastIndex(name, ".")+1:]
				if sel, isSel := n.Fun.(*ast.SelectorExpr); isSel && name == "" && sel.Sel.Name == "Register" {
					found[nameOf(sel.X)] = true
				} else if strings.HasPrefix(last, "Register") || strings.HasPrefix(last, "register") {
					found[name] = true
				}
			}
			return true
		})
	}
}

func registered() *temporaltest.Registry { return temporaltest.Registered(registerWorkflows) }

// registrations returns the lines of a file that register a workflow.
func registrations(t *testing.T, path string) []int {
	t.Helper()
	src, err := os.ReadFile(path)
	require.NoError(t, err)
	if !strings.Contains(string(src), "RegisterWorkflow") && !strings.Contains(string(src), "RegisterDynamicWorkflow") {
		return nil
	}
	files := token.NewFileSet()
	f, err := parser.ParseFile(files, path, src, 0)
	require.NoError(t, err)
	var lines []int
	ast.Inspect(f, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, isSel := call.Fun.(*ast.SelectorExpr); isSel && slices.Contains([]string{"RegisterWorkflow", "RegisterWorkflowWithOptions", "RegisterDynamicWorkflow"}, sel.Sel.Name) {
				lines = append(lines, files.Position(call.Pos()).Line)
			}
		}
		return true
	})
	return lines
}

// TestRecordHistories makes the histories that are missing: make
// record-histories. It never writes over one that is there.
func TestRecordHistories(t *testing.T) {
	temporaltest.RecordMissing(t, histories, registerWorkflows, historyCases(), embedtemporal.QueueGPU, embedtemporal.QueueCPU)
}
