package codelimits

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
)

var mongoOptions = map[string]bool{
	"go.mongodb.org/mongo-driver/mongo/options":    true,
	"go.mongodb.org/mongo-driver/v2/mongo/options": true,
}

// builds says whether e is options.Client of the Mongo driver: by its import name, dot
// imported, or a variable that holds it.
func (t *follower) builds(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.SelectorExpr:
		if s, ok := t.slotOf(x); ok && t.vars[s].builder {
			return true
		}
		if v, ok := t.literalField(x); ok {
			return t.builds(v)
		}
		of, ok := x.X.(*ast.Ident)
		if !ok || x.Sel.Name != "Client" || !mongoOptions[t.imports[of.Name]] {
			return false
		}
		_, named := t.info.Uses[of].(*types.PkgName)
		return named // a variable of the same name is not the package
	case *ast.Ident:
		if s, ok := t.slotOf(x); ok && t.vars[s].builder {
			return true
		}
		// nothing of a dot import resolves: the driver is not read
		return x.Name == "Client" && t.info.Uses[x] == nil && t.dotted
	}
	return false
}

// dotsMongo looks at every dot import: they share one name among the imports of a file.
func dotsMongo(tree *ast.File) bool {
	return slices.ContainsFunc(tree.Imports, func(im *ast.ImportSpec) bool {
		at, err := strconv.Unquote(im.Path.Value)
		return err == nil && im.Name != nil && im.Name.Name == "." && mongoOptions[at]
	})
}

// identity is what e points at, when e is a pointer itself.
func (t *follower) identity(e ast.Expr) (token.Pos, slot) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return t.identity(x.X)
	case *ast.UnaryExpr:
		if _, literal := x.X.(*ast.CompositeLit); literal && x.Op == token.AND {
			return x.Pos(), slot{}
		}
		if s, ok := t.slotOf(x.X); ok && x.Op == token.AND {
			return token.NoPos, s
		}
	case *ast.CallExpr:
		if t.builds(x.Fun) {
			return x.Pos(), slot{}
		}
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok {
			break
		}
		if sel.Sel.Name == "ApplyURI" || strings.HasPrefix(sel.Sel.Name, "Set") { // a builder gives itself back
			return t.identity(sel.X)
		}
	default:
		if s, ok := t.slotOf(e); ok {
			return t.vars[s].pointer, t.vars[s].ref
		}
	}
	return token.NoPos, slot{}
}
