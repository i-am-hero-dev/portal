package hookcli

import "mvdan.cc/sh/v3/syntax"

// reaches reports whether stmt has a wanted call that can run: a branch whose
// condition is known from the text (`if false`, `true ||`) is left out.
func (sc shellScan) reaches(stmt syntax.Node) (found bool) {
	syntax.Walk(stmt, func(n syntax.Node) bool {
		if found {
			return false
		}
		switch n := n.(type) {
		case *syntax.BinaryCmd:
			val, known := result(n.X)
			if known && (n.Op == syntax.AndStmt && !val || n.Op == syntax.OrStmt && val) {
				found = sc.reaches(n.X)
				return false
			}
		case *syntax.IfClause:
			found = sc.reachesIf(n)
			return false
		case *syntax.WhileClause:
			if val, known := lastResult(n.Cond); known && val == n.Until {
				found = sc.anyReached(n.Cond)
				return false
			}
		case *syntax.FuncDecl:
			// Who calls a function is not followed: its body does not count. In
			// zsh one without a name runs at once.
			return n.Name == nil && len(n.Names) == 0
		case *syntax.Stmt:
			found = sc.heredocRuns(n)
		case *syntax.CallExpr:
			found = sc.callCounts(words(n.Args))
		}
		return !found
	})
	return found
}

func (sc shellScan) anyReached(stmts []*syntax.Stmt) bool {
	for _, s := range stmts {
		if sc.reaches(s) {
			return true
		}
		if exits(s) {
			return false
		}
	}
	return false
}

// reachesIf looks at the condition and the branches it leaves open. An elif is
// an IfClause in Else, an else one without a condition.
func (sc shellScan) reachesIf(n *syntax.IfClause) bool {
	if sc.anyReached(n.Cond) {
		return true
	}
	val, known := lastResult(n.Cond)
	if len(n.Cond) == 0 { // else
		val, known = true, true
	}
	if (!known || val) && sc.anyReached(n.Then) {
		return true
	}
	return n.Else != nil && (!known || !val) && sc.reachesIf(n.Else)
}

// result is how stmt ends, when that is known from the text: true, : and false,
// alone or in a chain.
func result(stmt *syntax.Stmt) (val, known bool) {
	if stmt.Background || stmt.Coprocess {
		return false, false
	}
	switch c := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		if len(c.Args) > 0 {
			name := words(c.Args[:1])[0]
			val, known = name != "false", name == "true" || name == ":" || name == "false"
		}
	case *syntax.BinaryCmd:
		val, known = chainResult(c)
	case *syntax.Subshell:
		val, known = lastResult(c.Stmts)
	case *syntax.Block:
		val, known = lastResult(c.Stmts)
	}
	return val != stmt.Negated, known
}

func chainResult(c *syntax.BinaryCmd) (val, known bool) {
	x, xKnown := result(c.X)
	y, yKnown := result(c.Y)
	switch c.Op {
	case syntax.AndStmt:
		return x && y, xKnown && yKnown || xKnown && !x || yKnown && !y
	case syntax.OrStmt:
		return x || y, xKnown && yKnown || xKnown && x || yKnown && y
	}
	return false, false // a pipe
}

func lastResult(stmts []*syntax.Stmt) (val, known bool) {
	if len(stmts) == 0 {
		return false, false
	}
	return result(stmts[len(stmts)-1])
}

// exits: nothing after an `exit` of its own runs.
func exits(stmt *syntax.Stmt) bool {
	call, is := stmt.Cmd.(*syntax.CallExpr)
	return is && !stmt.Background && len(call.Args) > 0 && words(call.Args[:1])[0] == "exit"
}
