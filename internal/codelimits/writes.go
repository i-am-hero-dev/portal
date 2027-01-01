package codelimits

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
)

// assign reads the whole right side, with the calls in it, before anything is written.
func (t *follower) assign(to, from []ast.Expr) {
	for _, e := range from {
		ast.Inspect(e, t.visit)
	}
	values := make([]incoming, 0, len(from))
	for _, e := range from {
		values = append(values, t.read(e))
	}
	counts := make([]constant.Value, len(to))
	for i := range to {
		if len(to) == len(from) {
			counts[i] = t.value(from[i])
		}
	}
	known := make([]bool, len(from)) // all are read before any is written
	for i, e := range from {
		known[i] = t.written(e)
	}
	for i := range to {
		// of `c, err :=` the first one is the client
		if i < len(values) && (len(to) == len(from) || len(from) == 1) {
			t.write(to[i], values[i])
		}
		var one ast.Expr
		if len(to) == len(from) && known[i] {
			one = from[i]
		}
		t.remember(to[i], one)
		t.count(to[i], counts[i])
	}
}

// extend is `+=` and its like: the variable keeps what it had, and nobody knows the whole.
func (t *follower) extend(to, from []ast.Expr) {
	for i := range to {
		ast.Inspect(from[i], t.visit)
		if s, ok := t.slotOf(to[i]); ok {
			t.vars[s] = t.vars[s].or(t.eval(from[i]))
		}
		t.remember(to[i], nil)
		t.count(to[i], nil)
	}
}

// parts notes what is known of the parts of e: of a copy, and of a literal at any depth.
func (t *follower) parts(e ast.Expr, path string, into map[string]held) {
	e = ast.Unparen(e)
	source := e
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = ast.Unparen(u.X)
		if path != "" { // a variable that is a pointer is followed by its ref, not copied
			source = e
		}
	}
	if s, ok := t.slotOf(source); ok { // a copy has the parts of what it copies
		for k, v := range t.vars {
			if rest, under := below(k, s); under {
				into[path+rest] = v
			}
		}
	}
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return
	}
	for i, el := range lit.Elts {
		if name, value, ok := t.element(lit, i, el); ok {
			into[path+name] = t.eval(value)
			t.parts(value, path+name, into)
		}
	}
}

// element is the part of a literal that one element fills: a field or a constant index.
func (t *follower) element(lit *ast.CompositeLit, i int, el ast.Expr) (string, ast.Expr, bool) {
	if kv, ok := el.(*ast.KeyValueExpr); ok {
		if t.wide && t.list(lit) { // its key is a position, also one that is not known here
			return t.position(lit, i), kv.Value, true
		}
		if at, constant := t.index(t.info.TypeOf(lit), kv.Key); constant { // the name of a field is no constant
			return at, kv.Value, true
		}
		if key, ok := kv.Key.(*ast.Ident); ok {
			return "." + key.Name, kv.Value, true
		}
		return "", nil, false
	}
	typ := t.info.TypeOf(lit)
	if typ == nil {
		return "", nil, false
	}
	switch under := typ.Underlying().(type) {
	case *types.Struct:
		if i < under.NumFields() {
			return "." + under.Field(i).Name(), el, true
		}
	case *types.Slice, *types.Array:
		return t.position(lit, i), el, true
	}
	return "", nil, false
}

// below says whether k is a field of s, and which one.
func below(k, s slot) (string, bool) {
	rest, under := strings.CutPrefix(k.field, s.field)
	part := strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "[")
	return rest, under && k.obj == s.obj && k.name == s.name && part
}

// write replaces what was there, or adds to it in a branch that the dial is not part of.
func (t *follower) write(to ast.Expr, in incoming) {
	maybe := t.maybe(to)
	if star, through := to.(*ast.StarExpr); through {
		t.writeThrough(star.X, in.value, maybe)
		return
	}
	s, ok := t.slotOf(to)
	if !ok {
		return
	}
	value, replaced := in.value, false
	t.aim(s, in, maybe)
	if old := t.vars[s]; maybe && (value.pointer != old.pointer || value.ref != old.ref) {
		value.either = true
	}
	if options, ok := addressOf(s); ok { // the address of options
		t.addressed(options, value.local, maybe)
		value.address = true // and the field itself, below
		replaced = !maybe && !value.local
	}
	t.put(t.pointingAt(s), value, maybe) // a new value of a variable is what its pointers read
	if maybe {
		value = value.or(t.vars[s])
	} else {
		maps.DeleteFunc(t.vars, func(k slot, _ held) bool {
			_, under := below(k, s)
			return under
		})
		maps.DeleteFunc(t.aims, func(k slot, _ []slot) bool {
			_, under := below(k, s)
			return under
		})
	}
	t.vars[s] = value
	for rest, v := range in.fields {
		field := s
		field.field += rest
		old := t.vars[field]
		if maybe && (v.pointer != old.pointer || v.ref != old.ref) {
			v.either = true // a copy that may not run
		}
		t.vars[field] = v.or(old)
	}
	if replaced {
		t.replacedLocal(s)
	}
}

// replacedLocal reads again what holds s: each is local only if a part of it still is.
func (t *follower) replacedLocal(s slot) {
	var holders []slot
	for k := range t.vars {
		if _, holds := below(s, k); holds {
			holders = append(holders, k)
		}
	}
	// The innermost first: an outer one is read from what the inner ones now say.
	slices.SortFunc(holders, func(a, b slot) int { return len(b.field) - len(a.field) })
	for _, h := range holders {
		v := t.vars[h]
		v.local = false
		for k, part := range t.vars {
			if _, under := below(k, h); under && part.local {
				v.local = true
			}
		}
		t.vars[h] = v
	}
}

// writeThrough is *p = value: it replaces what p points at, under every name of it.
func (t *follower) writeThrough(pointer ast.Expr, value held, maybe bool) {
	s, ok := t.slotOf(pointer)
	if !ok {
		return
	}
	names := t.sameAs(s)
	maybe = maybe || t.vars[s].either // then nobody knows which storage this replaces
	if target := t.vars[s].ref; target != (slot{}) {
		names = append(names, target)
	}
	t.put(names, value, maybe)
}

// put gives names of one storage its new value; each keeps what it points at.
func (t *follower) put(names []slot, value held, maybe bool) {
	for _, s := range names {
		old, v := t.vars[s], value
		v.pointer, v.ref, v.client = old.pointer, old.ref, old.client
		if maybe {
			v = v.or(old)
		}
		t.vars[s] = v
	}
}

// configure is a method that gives options an address, as a statement.
func (t *follower) configure(e ast.Expr) {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "ApplyURI" && sel.Sel.Name != "SetHosts" {
		return
	}
	if s, ok := t.slotOf(sel.X); ok {
		value := t.eval(call)
		value.options, value.client = t.vars[s].options, t.vars[s].client
		maybe := t.maybe(sel.X)
		// The new address replaces the one before only where the function runs as it reads and
		// the address is known: written out, or held by a variable that the text order tells.
		replaces := !t.jumps && !maybe && !slices.ContainsFunc(call.Args, func(a ast.Expr) bool { return !t.written(a) })
		if replaces {
			value.local = slices.ContainsFunc(call.Args, func(a ast.Expr) bool { return t.eval(a).local })
		}
		t.write(sel.X, incoming{value: value})
		t.addressed(s, value.local, maybe)
		if replaces && !value.local {
			t.replacedLocal(s)
		}
	}
}
