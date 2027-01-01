package codelimits

import (
	"cmp"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
)

// held is what a variable or an expression holds, as far as a dial is concerned.
type held struct {
	local   bool      // a written address of this machine
	address bool      // an address of any kind was given
	options bool      // options written out here
	client  bool      // the client that the dial makes, or a handle from it
	builder bool      // options.Client of the Mongo driver itself, not yet called
	pointer token.Pos // where the pointer to options was made: its copies are the same options
	ref     slot      // the variable that this pointer points to; a copy of its value has none
	either  bool      // assigned in a part that may not run: it may be one of several options
}

func (h held) or(o held) held {
	return held{h.local || o.local, h.address || o.address, h.options || o.options, h.client || o.client,
		h.builder || o.builder, cmp.Or(h.pointer, o.pointer), cmp.Or(h.ref, o.ref), h.either || o.either}
}

// slot is a variable by its declaration, or a field of one. Without a declaration in this
// file it goes by its name.
type slot struct {
	obj   types.Object
	name  string
	field string
}

// follower reads a function in the order of its text.
type follower struct {
	info     *types.Info
	scope    *types.Scope      // of the file
	own      *types.Info       // of the file alone: the constants of the narrow reading
	wide     bool              // see dials
	imports  map[string]string // of its file
	dotted   bool              // its file dot imports the options of the Mongo driver
	dial     *ast.CallExpr
	branches []ast.Node            // the parts that may not run
	jumps    bool                  // a goto: the order of the text may not be the order of the run
	hidden   map[types.Object]bool // variables whose value the text order does not tell
	known    map[types.Object]bool // variables that hold a known address
	vars     map[slot]held
	aims     map[slot][]slot                 // see aim
	counts   map[types.Object]constant.Value // see count
	lists    map[*ast.CompositeLit][]string  // the indices of the elements of each list literal
	given    held                            // what the arguments of the dial held when it was made
	asked    []bool                          // true for each operation on its client
	load     *loader
	inside   map[*ast.FuncDecl]bool // the methods that are being read, so that none reads itself
	straight bool                   // the method being read changes nothing, see straight
	fresh    map[types.Object]bool  // see untouched
	self     types.Object           // the receiver of the method that is being read
	returns  func(*ast.ReturnStmt)  // takes each return of that method
}

func (f *source) follow(node ast.Node, dial *ast.CallExpr, wide bool) *follower {
	t := f.prepared(node, dial, wide)
	ast.Inspect(node, t.visit)
	return t
}

// prepared is a follower of node that has read nothing yet.
func (f *source) prepared(node ast.Node, dial *ast.CallExpr, wide bool) *follower {
	if f.binds == nil {
		f.binds = f.load.bindings(f)
	}
	t := &follower{info: f.binds, scope: f.binds.Scopes[f.tree], imports: f.imports, own: f.alone(), wide: wide,
		dotted: dotsMongo(f.tree), dial: dial, vars: map[slot]held{},
		aims: map[slot][]slot{}, counts: map[types.Object]constant.Value{}, load: f.load}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.IfStmt:
			t.branches = append(t.branches, x.Body)
			if x.Else != nil {
				t.branches = append(t.branches, x.Else)
			}
		case *ast.ForStmt:
			t.branches = append(t.branches, x.Body)
			if x.Post != nil && !onePass(x) {
				t.branches = append(t.branches, x.Post)
			}
		case *ast.FuncLit: // it may never be called, or run later
			t.branches = append(t.branches, x.Body)
		case *ast.RangeStmt:
			t.branches = append(t.branches, x.Body)
		case *ast.CaseClause, *ast.CommClause:
			t.branches = append(t.branches, x)
		}
		if b, ok := n.(*ast.BranchStmt); ok && (b.Tok == token.GOTO || b.Label != nil) {
			t.jumps = true
		}
		return true
	})
	t.bindRanged(node)
	t.fresh = t.untouched(node)
	t.hidden, t.known = t.unordered(node), map[types.Object]bool{}
	return t
}

func (t *follower) visit(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.ReturnStmt:
		if t.returns != nil {
			t.returns(x)
			return false
		}
	case *ast.FuncLit:
		if take := t.returns; take != nil { // its returns are its own
			t.returns = nil
			ast.Inspect(x.Body, t.visit)
			t.returns = take
			return false
		}
	case *ast.AssignStmt:
		if x.Tok == token.ASSIGN || x.Tok == token.DEFINE {
			t.assign(x.Lhs, x.Rhs)
		} else {
			t.extend(x.Lhs, x.Rhs)
		}
		return false
	case *ast.ValueSpec:
		to := make([]ast.Expr, len(x.Names))
		for i, id := range x.Names {
			to[i] = id
		}
		t.assign(to, x.Values)
		return false
	case *ast.RangeStmt:
		t.ranged(x)
		return false
	case *ast.ForStmt:
		if onePass(x) { // in the order of the run: the body reads what the post has not written
			for _, part := range []ast.Node{x.Init, x.Cond, x.Body, x.Post} {
				ast.Inspect(part, t.visit)
			}
			return false
		}
	case *ast.ExprStmt:
		t.configure(x.X)
	case *ast.CallExpr:
		if x == t.dial {
			for _, a := range x.Args {
				t.given = t.given.or(t.eval(a))
			}
		}
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok && slices.Contains(operations, sel.Sel.Name) {
			t.asked = append(t.asked, t.client(sel.X))
		}
	}
	return true
}

// client says whether e is the client of the dial, a name of it or a handle from it.
func (t *follower) client(e ast.Expr) bool {
	if s, ok := t.slotOf(e); ok && t.vars[s].client {
		return true
	}
	switch x := e.(type) {
	case *ast.CallExpr:
		return x == t.dial || t.client(x.Fun)
	case *ast.SelectorExpr:
		return t.client(x.X)
	case *ast.ParenExpr:
		return t.client(x.X)
	}
	return false
}

// eval reads an expression with what its variables hold now.
func (t *follower) eval(e ast.Expr) held {
	var out held
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			out.local = out.local || x.Kind == token.STRING && localServer.MatchString(x.Value)
		case *ast.CompositeLit:
			out.options = true
		case *ast.CallExpr:
			// the builder of the Mongo driver: options.Client() and what gives it an address
			if t.builds(x.Fun) {
				out.options = true
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				out.address = out.address || sel.Sel.Name == "ApplyURI" || sel.Sel.Name == "SetHosts"
			}
		case *ast.KeyValueExpr:
			if key, ok := x.Key.(*ast.Ident); ok && key.Name == "Addr" || ok && key.Name == "Hosts" {
				out.address = true
			}
			out = out.or(t.eval(x.Value))
			return false // the key is no variable
		case *ast.SelectorExpr:
			if v, ok := t.methodResult(x); ok {
				out = out.or(v)
				return false
			}
			if s, ok := t.slotOf(x); ok {
				out = out.or(t.vars[s])
				if t.ofSelf(s) && t.field(x) { // one entry of the receiver, not all of it
					return false
				}
			}
			if v, ok := t.literalField(x); ok && x.Sel.Name == "Client" {
				out = out.or(t.eval(v))
				return false
			}
			if x.Sel.Name == "Client" && !t.field(x) { // a factory's own options are not what it makes
				receiver := t.eval(x.X)
				receiver.options = false
				out = out.or(receiver)
				return false
			}
		case *ast.IndexExpr:
			if s, ok := t.slotOf(x); ok {
				v, there := t.vars[s]
				out = out.or(v)
				// where nothing can have changed it, a known entry is that entry alone
				if t.ofSelf(s) || there && t.straight {
					return false
				}
			}
		case *ast.Ident:
			if s, ok := t.slotOf(x); ok {
				out = out.or(t.vars[s])
			}
		}
		return true
	})
	// The parts of e give its flags only: a pointer among them is not what e itself is.
	out.pointer, out.ref = t.identity(e)
	out.client = t.client(e)
	out.builder = t.builds(e)
	return out
}

func within(n, of ast.Node) bool { return n.Pos() >= of.Pos() && n.End() <= of.End() }
