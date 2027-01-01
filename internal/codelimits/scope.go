package codelimits

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
)

// receiver is the name of the type that has a method.
func receiver(l *ast.FieldList) string {
	e := l.List[0].Type
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr: // a generic type
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// locals are the names that a function gives to its parameters, variables and fields: a
// variable `run` is not the helper run. In `env := env(t)` the second one is the helper.
func locals(node ast.Node) map[string]bool {
	out, helper := map[string]bool{}, map[string]bool{}
	add := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok {
			out[id.Name] = true
		}
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			add(x.Name)
		case *ast.Field:
			for _, id := range x.Names {
				add(id)
			}
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE {
				return true
			}
			for _, e := range x.Lhs {
				add(e)
				if id, ok := e.(*ast.Ident); ok && callsOf(x.Rhs, id.Name) {
					helper[id.Name] = true
				}
			}
		case *ast.RangeStmt:
			add(x.Key)
			add(x.Value)
		case *ast.ValueSpec:
			for _, id := range x.Names {
				add(id)
			}
		case *ast.KeyValueExpr:
			add(x.Key)
		}
		return true
	})
	for name := range helper {
		delete(out, name)
	}
	return out
}

func callsOf(values []ast.Expr, name string) bool {
	return slices.ContainsFunc(values, func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == name
	})
}

// assigned are the variables that a function sets and did not make, with what they get.
// The value of a local one stands for its name: `c := Start(); db = c.Session()`.
func assigned(d *ast.FuncDecl) map[string]ast.Node {
	own, values, sets := locals(d), map[string][]ast.Stmt{}, map[string][]ast.Stmt{}
	ast.Inspect(d.Body, func(n ast.Node) bool {
		x, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		value := make([]ast.Stmt, 0, len(x.Rhs))
		for _, e := range x.Rhs {
			value = append(value, &ast.ExprStmt{X: e})
		}
		for _, e := range x.Lhs {
			id, ok := e.(*ast.Ident)
			switch {
			case !ok || id.Name == "_" || id.Name == "err":
			case x.Tok == token.DEFINE || own[id.Name]:
				values[id.Name] = append(values[id.Name], value...)
			default:
				sets[id.Name] = append(sets[id.Name], value...)
			}
		}
		return true
	})
	out := map[string]ast.Node{}
	for name, list := range sets {
		seen := map[string]bool{}
		for i := 0; i < len(list); i++ { // it grows by the values of the local names in it
			ast.Inspect(list[i], func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && !seen[id.Name] {
					seen[id.Name] = true
					list = append(list, values[id.Name]...)
				}
				return true
			})
		}
		out[name] = &ast.BlockStmt{List: list}
	}
	return out
}

// runsDocker: exec.Command("docker", …), or CommandContext.
func (f *source) runsDocker(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !strings.HasPrefix(sel.Sel.Name, "Command") {
		return false
	}
	if id, ok := sel.X.(*ast.Ident); !ok || f.imports[id.Name] != "os/exec" {
		return false
	}
	return slices.ContainsFunc(call.Args, func(a ast.Expr) bool {
		lit, ok := a.(*ast.BasicLit)
		return ok && lit.Value == `"docker"`
	})
}
