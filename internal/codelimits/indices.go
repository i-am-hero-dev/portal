package codelimits

import (
	"go/ast"
	"go/constant"
	"go/types"
	"strconv"
)

// index names an element by the value of a constant index, however it is written.
func (t *follower) index(container types.Type, e ast.Expr) (string, bool) {
	v := t.value(e)
	if id, ok := ast.Unparen(e).(*ast.Ident); ok && v == nil && t.straight {
		v = t.counts[t.info.ObjectOf(id)]
	}
	if v != nil {
		return "[" + t.keyType(container, e) + v.ExactString() + "]", true
	}
	if lit, ok := e.(*ast.BasicLit); ok {
		return "[" + lit.Value + "]", true
	}
	return "", false
}

// count notes the constant that a variable holds, where the order of the text tells it.
func (t *follower) count(to ast.Expr, v constant.Value) {
	id, ok := to.(*ast.Ident)
	if !ok {
		return
	}
	if obj := t.info.ObjectOf(id); obj != nil {
		delete(t.counts, obj)
		if v != nil && !t.hidden[obj] && !t.jumps {
			t.counts[obj] = v
		}
	}
}

// keyType tells the keys of a map of interfaces apart, where 'a' and 97 are two.
func (t *follower) keyType(container types.Type, key ast.Expr) string {
	if container == nil {
		return ""
	}
	m, ok := container.Underlying().(*types.Map)
	of := t.info.TypeOf(key)
	if !ok || !types.IsInterface(m.Key()) || of == nil {
		return ""
	}
	of = types.Default(of)
	if basic, ok := of.(*types.Basic); ok { // rune is int32 and byte is uint8
		of = types.Typ[basic.Kind()]
	}
	return of.String() + " "
}

// position is the index of element i of a list: one after the one before, or its key.
func (t *follower) position(lit *ast.CompositeLit, i int) string {
	if at, done := t.lists[lit]; done {
		return at[i]
	}
	out, n := make([]string, len(lit.Elts)), int64(-1)
	for j, el := range lit.Elts {
		n++
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if v := t.value(kv.Key); v != nil && v.Kind() == constant.Int {
				n, _ = constant.Int64Val(v)
			}
		}
		out[j] = "[" + strconv.FormatInt(n, 10) + "]"
	}
	if t.lists == nil {
		t.lists = map[*ast.CompositeLit][]string{}
	}
	t.lists[lit] = out
	return out[i]
}
