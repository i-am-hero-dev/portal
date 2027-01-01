package codelimits

import (
	"go/ast"
	"go/types"
	"maps"
)

// methodResult is what a method named Client gives: its returns say it, not all that its
// receiver holds. A method outside the repository leaves only what the receiver holds.
func (t *follower) methodResult(x *ast.SelectorExpr) (held, bool) {
	of := t.info.TypeOf(x.X)
	if x.Sel.Name != "Client" || t.field(x) {
		return held{}, false
	}
	if _, ok := t.literalField(x); ok {
		return held{}, false
	}
	if of != nil {
		found, path, _ := types.LookupFieldOrMethod(of, true, nil, x.Sel.Name)
		if fn, ok := found.(*types.Func); ok && len(path) == 1 {
			if f, decl := t.load.declared(fn.Origin()); decl != nil {
				in := t.receiver(x.X)
				id, _ := ast.Unparen(x.X).(*ast.Ident)
				in.untouched = literalOf(x.X) || id != nil && t.fresh[t.info.Uses[id]]
				return t.returned(f, decl, in), true
			}
		}
	}
	receiver := t.eval(x.X)
	receiver.options = false // a factory's own options are not what it makes
	return receiver, true
}

// returned reads the method with the parts of its receiver in place. The whole receiver is
// there from the start; a read of one entry gives that entry alone.
func (t *follower) returned(f *source, decl *ast.FuncDecl, of incoming) held {
	var out held
	if t.inside[decl] || decl.Body == nil {
		return out
	}
	sub := f.prepared(decl.Body, nil, t.wide)
	sub.inside = maps.Clone(t.inside)
	if sub.inside == nil {
		sub.inside = map[*ast.FuncDecl]bool{}
	}
	sub.inside[decl] = true
	sub.straight = of.untouched && sub.straightBody(decl.Body)
	if names := decl.Recv.List[0].Names; len(names) > 0 {
		sub.self = sub.info.Defs[names[0]]
	}
	if sub.self != nil {
		for path, v := range of.fields {
			sub.vars[slot{obj: sub.self, field: path}] = v
		}
		whole := of.value
		whole.options = false // a factory's own options are not what it makes
		whole.ref = slot{}    // a variable of the caller: its parts are here already
		sub.vars[slot{obj: sub.self}] = whole
	}
	sub.returns = func(x *ast.ReturnStmt) {
		results := x.Results
		if len(results) == 0 && decl.Type.Results != nil { // the named ones
			for _, field := range decl.Type.Results.List {
				for _, name := range field.Names {
					results = append(results, name)
				}
			}
		}
		for _, r := range results {
			ast.Inspect(r, sub.visit)
			out = out.or(sub.eval(r))
			if id, ok := operand(r).(*ast.Ident); ok && sub.self != nil && sub.info.Uses[id] == sub.self {
				out = out.or(of.value)
			}
		}
	}
	ast.Inspect(decl.Body, sub.visit)
	return out
}

// ofSelf says whether s is a part of the receiver of the method that is being read.
func (t *follower) ofSelf(s slot) bool { return t.self != nil && s.obj == t.self && s.field != "" }
