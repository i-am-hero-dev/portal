package codelimits

import (
	"go/ast"
	"go/token"
	"slices"
)

// incoming is what an assignment brings: a value, and what is known of its fields.
type incoming struct {
	value  held
	fields map[string]held
	aims   []slot // what else it may point at than value.ref says
	// of a receiver: nothing can have rearranged its entries, see untouched
	untouched bool
}

func (t *follower) read(e ast.Expr) incoming {
	in := incoming{value: t.eval(e), fields: map[string]held{}}
	t.parts(e, "", in.fields)
	if s, ok := t.slotOf(ast.Unparen(e)); ok {
		in.aims = t.aims[s]
	}
	return in
}

// aim notes every variable that s may point at: a write that may not run adds to them.
func (t *follower) aim(s slot, in incoming, maybe bool) {
	aims := slices.Clone(in.aims)
	if in.value.ref != (slot{}) {
		aims = append(aims, in.value.ref)
	}
	if maybe {
		aims = append(aims, t.aims[s]...)
	}
	t.aims[s] = aims
}

// receiver is what is known of the receiver e, through every pointer that it may hold.
func (t *follower) receiver(e ast.Expr) incoming {
	for {
		u, address := e.(*ast.UnaryExpr)
		switch {
		case address && u.Op == token.AND:
			e = u.X
		case operand(e) != e:
			e = operand(e)
		default:
			in := t.read(e)
			s, ok := t.slotOf(e)
			if !ok {
				return in
			}
			for _, to := range append(t.aims[s], t.vars[s].ref) {
				if to != (slot{}) {
					t.join(&in, to)
				}
			}
			return in
		}
	}
}

// join adds what the variable to holds, with its parts.
func (t *follower) join(in *incoming, to slot) {
	in.value = in.value.or(t.vars[to])
	for k, v := range t.vars {
		if rest, under := below(k, to); under {
			in.fields[rest] = in.fields[rest].or(v)
		}
	}
}
