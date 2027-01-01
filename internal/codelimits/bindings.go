package codelimits

import (
	"go/ast"
	"go/token"
	"slices"
)

// ranged reads what is ranged over, then binds key and value apart, then reads the body.
func (t *follower) ranged(x *ast.RangeStmt) {
	ast.Inspect(x.X, t.visit)
	key, value, surely := t.entries(x.X)
	bind := func(to ast.Expr, v held) {
		if to == nil {
			return
		}
		if s, ok := t.slotOf(to); ok && !surely { // an empty source leaves what was there
			v = v.or(t.vars[s])
		}
		t.write(to, incoming{value: v})
	}
	bind(x.Key, key)
	bind(x.Value, value)
	ast.Inspect(x.Body, t.visit)
}

// entries is what a key and a value of e may hold, and whether e surely has one. Only a
// literal gives the identity of its elements: of a list in a variable, its flags alone.
func (t *follower) entries(e ast.Expr) (key, value held, surely bool) {
	lit, ok := ast.Unparen(e).(*ast.CompositeLit)
	if !ok {
		v := t.eval(e)
		v = held{local: v.local, client: v.client}
		return v, v, false
	}
	for _, el := range lit.Elts {
		if kv, keyed := el.(*ast.KeyValueExpr); keyed {
			key, el = key.or(t.eval(kv.Key)), kv.Value
		}
		value = value.or(t.eval(el))
	}
	value.either = value.either || len(lit.Elts) > 1
	return key, value, len(lit.Elts) > 0
}

// onePass is a loop that surely runs once, then its post: `for i := 0; i < 1; i++`, with a post
// that adds one and nothing else that writes the counter, and never left.
func onePass(x *ast.ForStmt) bool {
	init, ok := x.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
		return false
	}
	i, ok := init.Lhs[0].(*ast.Ident)
	cond, less := x.Cond.(*ast.BinaryExpr)
	if !ok || !less || cond.Op != token.LSS || !isName(cond.X, i.Name) || !literal(init.Rhs[0], "0") || !literal(cond.Y, "1") {
		return false
	}
	return addsOne(x.Post, i.Name) && !slices.ContainsFunc([]ast.Node{x.Body, x.Post}, func(n ast.Node) bool {
		return leaves(n) || n != x.Post && writes(n, i.Name)
	})
}

// addsOne is `i++`, `i += 1` or an assignment that gives i the value i+1.
func addsOne(post ast.Stmt, name string) bool {
	switch p := post.(type) {
	case *ast.IncDecStmt:
		return p.Tok == token.INC && isName(p.X, name)
	case *ast.AssignStmt:
		if p.Tok == token.ADD_ASSIGN {
			return len(p.Lhs) == 1 && isName(p.Lhs[0], name) && literal(p.Rhs[0], "1")
		}
		at := slices.IndexFunc(p.Lhs, func(e ast.Expr) bool { return isName(e, name) })
		if p.Tok != token.ASSIGN || at < 0 || len(p.Lhs) != len(p.Rhs) {
			return false
		}
		sum, ok := p.Rhs[at].(*ast.BinaryExpr)
		return ok && sum.Op == token.ADD && isName(sum.X, name) && literal(sum.Y, "1")
	}
	return false
}

func leaves(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.BranchStmt, *ast.ReturnStmt:
			found = true
		}
		return !found
	})
	return found
}

// writes says whether n assigns the variable or takes its address, so that it may change.
func writes(n ast.Node, name string) bool {
	found := false
	is := func(e ast.Expr) { found = found || e != nil && isName(ast.Unparen(e), name) }
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for _, to := range x.Lhs {
				is(to)
			}
		case *ast.RangeStmt:
			is(x.Key)
			is(x.Value)
		case *ast.IncDecStmt:
			is(x.X)
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				is(x.X)
			}
		}
		return !found
	})
	return found
}

func isName(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func literal(e ast.Expr, value string) bool {
	lit, ok := e.(*ast.BasicLit)
	return ok && lit.Value == value
}
