package codelimits

import (
	"go/ast"
	"go/token"
	"go/types"
)

// straightBody says whether body only defines variables and returns, and hands no variable to
// a call. Then no entry can have changed since its literal or copy, and it may be read alone.
func (t *follower) straightBody(body *ast.BlockStmt) bool {
	for _, s := range body.List {
		switch x := s.(type) {
		case *ast.ReturnStmt, *ast.DeclStmt:
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE {
				return false
			}
		default:
			return false
		}
	}
	changes := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			changes = true
		case *ast.CallExpr:
			for _, a := range x.Args {
				_, written := a.(*ast.BasicLit)
				changes = changes || !written
			}
			switch fun := ast.Unparen(x.Fun).(type) {
			case *ast.SelectorExpr: // any method may write it; only a package's function may not
				id, ok := fun.X.(*ast.Ident)
				if ok {
					_, ok = t.info.Uses[id].(*types.PkgName)
				}
				changes = changes || !ok
			case *ast.Ident: // a variable that holds a function, so also a method of a variable
				_, held := t.info.Uses[fun].(*types.Var)
				changes = changes || held
			}
		}
		return !changes
	})
	return !changes
}

// untouched are the variables of node that are defined by a literal and then only asked for
// their Client: nothing there can have rearranged their entries.
func (t *follower) untouched(node ast.Node) map[types.Object]bool {
	out, asked := map[types.Object]bool{}, map[*ast.Ident]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := ast.Unparen(x.X).(*ast.Ident); ok && x.Sel.Name == "Client" {
				asked[id] = true
			}
		case *ast.AssignStmt:
			for i, to := range x.Lhs {
				id, ok := to.(*ast.Ident)
				if ok && x.Tok == token.DEFINE && len(x.Lhs) == len(x.Rhs) && literalOf(x.Rhs[i]) {
					out[t.info.Defs[id]] = true
				}
			}
		}
		return true
	})
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && !asked[id] {
			delete(out, t.info.Uses[id])
		}
		return true
	})
	return out
}

// literalOf says whether e is a composite literal, or the address of one.
func literalOf(e ast.Expr) bool {
	e = ast.Unparen(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = ast.Unparen(u.X)
	}
	_, ok := e.(*ast.CompositeLit)
	return ok
}
