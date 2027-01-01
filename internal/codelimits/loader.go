package codelimits

import (
	"go/ast"
	"go/types"
	"strings"
)

// loader type-checks the packages of the repository when follow asks, so that a type declared
// in another file or package is known, with its methods. It needs no build.
type loader struct {
	files    map[string][]*source // of one package: its folder, with _test, and its name
	imported map[string]*types.Package
	whole    map[string]*types.Info
}

func packageKey(pkg, name string) string { return pkg + " " + name }

// load gives every file the packages of all of them.
func load(files []*source) {
	l := &loader{files: map[string][]*source{}, imported: map[string]*types.Package{}, whole: map[string]*types.Info{}}
	for _, f := range files {
		k := packageKey(f.pkg, f.tree.Name.Name)
		l.files[k] = append(l.files[k], f)
		f.load = l
	}
}

// Import implements types.Importer for the packages of the repository: their ordinary files,
// declarations only.
func (l *loader) Import(path string) (*types.Package, error) {
	dir, ours := strings.CutPrefix(path, module)
	if path == strings.TrimSuffix(module, "/") { // the package of the root folder
		dir, ours = ".", true
	}
	if !ours {
		return nil, errNotRead
	}
	if pkg, seen := l.imported[dir]; seen {
		if pkg == nil { // an import cycle
			return nil, errNotRead
		}
		return pkg, nil
	}
	l.imported[dir] = nil
	var trees []*ast.File
	var of *source
	for _, same := range l.files {
		for _, f := range same {
			if f.pkg == dir && !f.test {
				trees, of = append(trees, f.tree), f
			}
		}
	}
	if of == nil {
		return nil, errNotRead
	}
	conf := types.Config{Importer: l, IgnoreFuncBodies: true, Error: func(error) {}}
	pkg, _ := conf.Check(path, of.fset, trees, nil) //nolint:errcheck // outside modules are missing on purpose
	l.imported[dir] = pkg
	return pkg, nil
}

// bindings are the types and objects of the package of f, with its tests.
func (l *loader) bindings(f *source) *types.Info {
	k := packageKey(f.pkg, f.tree.Name.Name)
	if info := l.whole[k]; info != nil {
		return info
	}
	info := &types.Info{ // Types: a literal filled by position needs the fields of its type
		Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Types:  map[ast.Expr]types.TypeAndValue{},
		Scopes: map[ast.Node]*types.Scope{},
	}
	var trees []*ast.File
	for _, same := range l.files[k] {
		trees = append(trees, same.tree)
	}
	conf := types.Config{Importer: l, Error: func(error) {}}
	conf.Check(f.pkg, f.fset, trees, info) //nolint:errcheck // outside modules are missing on purpose
	l.whole[k] = info
	return info
}

// declared finds the file and declaration of a method of the repository.
func (l *loader) declared(fn *types.Func) (*source, *ast.FuncDecl) {
	for _, same := range l.files {
		for _, f := range same {
			for _, d := range f.tree.Decls {
				if decl, ok := d.(*ast.FuncDecl); ok && decl.Recv != nil && decl.Name.Pos() == fn.Pos() {
					return f, decl
				}
			}
		}
	}
	return nil, nil
}
