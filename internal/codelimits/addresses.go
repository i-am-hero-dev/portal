package codelimits

import (
	"cmp"
	"go/ast"
	"slices"
	"strings"
)

// maybe says whether n is in a part that may not run before the dial.
func (t *follower) maybe(n ast.Node) bool {
	return slices.ContainsFunc(t.branches, func(b ast.Node) bool {
		return within(n, b) && (t.dial == nil || !within(t.dial, b)) // a method body has no dial
	})
}

// addressOf gives the options whose address s is.
func addressOf(s slot) (slot, bool) {
	for _, name := range []string{".Addr", ".Hosts"} {
		if options, ok := strings.CutSuffix(s.field, name); ok {
			s.field = options
			return s, true
		}
	}
	return s, false
}

// pointingAt are the variables that hold &s.
func (t *follower) pointingAt(s slot) []slot {
	var names []slot
	for name, v := range t.vars {
		if v.ref == s {
			names = append(names, name)
		}
	}
	return names
}

// sameAs are s and the other names of the options that it points at.
func (t *follower) sameAs(s slot) []slot {
	h, names := t.vars[s], []slot{s}
	for name, v := range t.vars {
		if name == s {
			continue
		}
		if h.ref != (slot{}) && v.ref == h.ref || h.pointer.IsValid() && v.pointer == h.pointer {
			names = append(names, name)
		}
	}
	return names
}

// addressed gives an address to options, under every name of the same storage. A name that
// only may be the same storage keeps what it had.
func (t *follower) addressed(options slot, local, maybe bool) {
	target := cmp.Or(t.vars[options].ref, options)
	names := t.sameAs(options)
	for _, s := range append(t.pointingAt(target), target) {
		if !slices.Contains(names, s) {
			names = append(names, s)
		}
	}
	either := t.vars[options].either
	for _, s := range names {
		old := t.vars[s]
		if !maybe && (s == options || !either && !old.either) {
			old.local, old.address = false, false
		}
		t.vars[s] = old.or(held{local: local, address: true})
	}
}
