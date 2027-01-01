package codelimits

import (
	"go/ast"
	"go/types"
)

// literalField is what a literal read in place gives its field, also when its type stays
// unresolved. A key of a known map, slice or array is no field.
func (t *follower) literalField(x *ast.SelectorExpr) (ast.Expr, bool) {
	if !t.mayBeField(x) {
		return nil, false
	}
	of := operand(x.X)
	if u, ok := of.(*ast.UnaryExpr); ok {
		of = operand(u.X)
	}
	lit, ok := of.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == x.Sel.Name {
				return kv.Value, true
			}
		}
	}
	return nil, false
}

// mayBeField is false when the type of x.X is known to give x.Sel no data: it is a method,
// or the type is no struct.
func (t *follower) mayBeField(x *ast.SelectorExpr) bool {
	of := t.info.TypeOf(x.X)
	if of == nil {
		return true
	}
	if found, _, _ := types.LookupFieldOrMethod(of, true, nil, x.Sel.Name); found != nil {
		_, data := found.(*types.Var)
		return data
	}
	under := of.Underlying()
	if p, ok := under.(*types.Pointer); ok {
		under = p.Elem().Underlying()
	}
	switch under.(type) {
	case *types.Map, *types.Slice, *types.Array:
		return false
	}
	return true
}
