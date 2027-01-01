package codelimits

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// unordered are the variables whose value at a use the order of the text does not tell:
// written in a part that their declaration is not in, captured by a closure, or by address.
func (t *follower) unordered(node ast.Node) map[types.Object]bool {
	out := map[types.Object]bool{}
	apart := func(n ast.Node, obj types.Object, part func(ast.Node) bool) bool {
		return slices.ContainsFunc(t.branches, func(b ast.Node) bool {
			return part(b) && within(n, b) && (obj.Pos() < b.Pos() || obj.Pos() >= b.End())
		})
	}
	written := func(e ast.Expr, always bool) {
		if id, ok := e.(*ast.Ident); ok {
			if obj := t.info.ObjectOf(id); obj != nil && (always || apart(id, obj, func(ast.Node) bool { return true })) {
				out[obj] = true
			}
		}
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for _, to := range x.Lhs {
				written(to, false)
			}
		case *ast.RangeStmt:
			written(x.Key, true)
			written(x.Value, true)
		case *ast.IncDecStmt:
			written(x.X, true)
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				written(x.X, true)
			}
		case *ast.FuncLit:
			ast.Inspect(x.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if obj := t.info.ObjectOf(id); obj != nil && (obj.Pos() < x.Pos() || obj.Pos() >= x.End()) {
						out[obj] = true
					}
				}
				return true
			})
		}
		return true
	})
	return out
}

// written is an address that is known here: a string literal, a variable that holds one,
// or a list of such.
func (t *follower) written(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.BasicLit:
		return x.Kind == token.STRING
	case *ast.CompositeLit:
		return !slices.ContainsFunc(x.Elts, func(el ast.Expr) bool {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				el = kv.Value
			}
			return !t.written(el)
		})
	case *ast.Ident:
		return t.known[t.info.ObjectOf(x)]
	}
	return false
}

// remember notes whether the variable to holds a known address after this assignment. Only
// a string: the elements of a list can be written without a write of the variable.
func (t *follower) remember(to, from ast.Expr) {
	id, ok := to.(*ast.Ident)
	if !ok {
		return
	}
	if obj := t.info.ObjectOf(id); obj != nil {
		t.known[obj] = from != nil && !t.hidden[obj] && t.text(from)
	}
}

// text is an address written as one string, or a variable that holds one.
func (t *follower) text(e ast.Expr) bool {
	if _, list := ast.Unparen(e).(*ast.CompositeLit); list {
		return false
	}
	return t.written(e)
}

// bindRanged names the variables that a range assigns to: the checker skips them when it
// does not know the type of what is ranged over.
func (t *follower) bindRanged(node ast.Node) {
	ast.Inspect(node, func(n ast.Node) bool {
		x, ok := n.(*ast.RangeStmt)
		if !ok || t.scope == nil {
			return true
		}
		for _, e := range []ast.Expr{x.Key, x.Value} {
			id, ok := e.(*ast.Ident)
			if !ok || t.info.ObjectOf(id) != nil {
				continue
			}
			if inner := t.scope.Innermost(id.Pos()); inner != nil {
				if _, obj := inner.LookupParent(id.Name, id.Pos()); obj != nil {
					t.info.Uses[id] = obj
				}
			}
		}
		return true
	})
}
