package codelimits

import (
	"errors"
	"go/ast"
	"go/types"
)

var errNotRead = errors.New("the types of other packages are not read")

// packages gives the import of a folder by its own outside tests, and nothing else.
type packages map[string]*types.Package

func (p packages) Import(path string) (*types.Package, error) {
	if pkg := p[path]; pkg != nil {
		return pkg, nil
	}
	return nil, errNotRead
}

// resolve finds out whose method each call in the packages with tests is. It reads no other
// package and needs no build: what it cannot tell comes from another one.
func resolve(files []*source) {
	type key struct{ pkg, name string }
	groups, tested := map[key][]*source{}, map[key]bool{}
	for _, f := range files {
		k := key{f.pkg, f.tree.Name.Name}
		groups[k] = append(groups[k], f)
		tested[k] = tested[k] || f.test && !inStorage(f.dir)
	}
	for k, same := range groups {
		outside := key{k.pkg + "_test", k.name + "_test"}
		if k.pkg != same[0].dir || !tested[k] && !tested[outside] { // outside ones come with theirs
			continue
		}
		pkg := typed(k.pkg, same, nil)
		typed(outside.pkg, groups[outside], packages{module + k.pkg: pkg})
		delete(tested, outside)
	}
	for k := range tested {
		if same := groups[k]; tested[k] && k.pkg != same[0].dir { // tests of a folder without any
			typed(k.pkg, same, nil)
		}
	}
}

func typed(path string, files []*source, known packages) *types.Package {
	if len(files) == 0 {
		return nil
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	trees := make([]*ast.File, 0, len(files))
	for _, f := range files {
		f.info = info
		trees = append(trees, f.tree)
	}
	conf := types.Config{Importer: known, Error: func(error) {}} // it goes on after each error
	pkg, _ := conf.Check(path, files[0].fset, trees, info)       //nolint:errcheck // other packages are missing on purpose
	return pkg
}

// method names the method of this folder that id calls, as read does, "" for another one.
func (f *source) method(id *ast.Ident) string {
	if f.info == nil {
		return ""
	}
	fn, ok := f.info.Uses[id].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Signature().Recv() == nil {
		return ""
	}
	t := types.Unalias(fn.Signature().Recv().Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	return fn.Pkg().Path() + ":" + n.Obj().Name() + "." + fn.Name()
}
