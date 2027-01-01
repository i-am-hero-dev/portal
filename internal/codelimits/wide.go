package codelimits

import (
	"go/ast"
	"go/constant"
	"go/types"
)

// base names what holds a part. In the wide reading a pointer leads to its variable as it is
// now, and a written dereference or parentheses change nothing.
func (t *follower) base(e ast.Expr) (slot, bool) {
	if !t.wide && !t.straight {
		return t.slotOf(e)
	}
	if star, ok := ast.Unparen(e).(*ast.StarExpr); ok {
		e = star.X
	}
	s, ok := t.slotOf(e)
	if v := t.vars[s]; v.ref != (slot{}) && !v.either {
		s = v.ref
	}
	return s, ok
}

// value is the constant that e stands for; only the wide reading knows those of other files.
func (t *follower) value(e ast.Expr) constant.Value {
	if !t.wide {
		return t.own.Types[e].Value
	}
	return t.info.Types[e].Value
}

// alone are the types of the file by itself, checked once.
func (f *source) alone() *types.Info {
	if f.own == nil {
		f.own = &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
		conf := types.Config{Importer: packages{}, Error: func(error) {}}
		conf.Check(f.pkg, f.fset, []*ast.File{f.tree}, f.own) //nolint:errcheck // other files are missing on purpose
	}
	return f.own
}

// list says whether lit is a slice or an array.
func (t *follower) list(lit *ast.CompositeLit) bool {
	typ := t.info.TypeOf(lit)
	if typ == nil {
		return false
	}
	switch typ.Underlying().(type) {
	case *types.Slice, *types.Array:
		return true
	}
	return false
}
