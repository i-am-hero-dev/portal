package codelimits

import (
	"go/ast"
	"go/types"
)

// slotOf names what e writes or reads: a variable, or a field or constant index of one.
func (t *follower) slotOf(e ast.Expr) (slot, bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		if t.wide || t.straight {
			return t.slotOf(x.X)
		}
	case *ast.Ident:
		obj := t.info.ObjectOf(x)
		if obj != nil {
			return slot{obj: obj}, x.Name != "_"
		}
		return slot{name: x.Name}, x.Name != "_"
	case *ast.SelectorExpr:
		s, ok := t.base(operand(x.X))
		s.field += "." + x.Sel.Name
		return s, ok
	case *ast.IndexExpr:
		if at, constant := t.index(t.info.TypeOf(x.X), x.Index); constant {
			s, ok := t.base(x.X)
			s.field += at
			return s, ok
		}
	}
	return slot{}, false
}

// operand is what a field is read from: (s) and (*p) name the same field as s and p.
func operand(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		default:
			return e
		}
	}
}

// field says whether x reads a data field, not a method: the type of x.X tells.
func (t *follower) field(x *ast.SelectorExpr) bool {
	of := t.info.TypeOf(x.X)
	if of == nil {
		return false
	}
	found, _, _ := types.LookupFieldOrMethod(of, true, nil, x.Sel.Name)
	_, is := found.(*types.Var)
	return is
}
