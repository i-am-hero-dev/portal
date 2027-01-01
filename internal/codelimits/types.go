package codelimits

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

// declare adds the types of the file and their methods. One inside a function is a type of
// its own, whatever other functions call theirs.
func (f *source) declare(all map[string]*declared) {
	for _, decl := range f.tree.Decls {
		local := map[string]string{}
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				at(all, f.pkg+"."+receiver(fn.Recv)).own[fn.Name.Name+f.signature(fn.Type)] = true
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if x, ok := n.(*ast.TypeSpec); ok {
					local[x.Name.Name] = fmt.Sprintf("%s@%d", f.rel, x.Pos())
				}
				return true
			})
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if x, ok := n.(*ast.TypeSpec); ok {
				key := local[x.Name.Name]
				if key == "" {
					key = f.pkg + "." + x.Name.Name
				}
				t := at(all, key)
				f.fill(t, x, local)
				if t.node = x; local[x.Name.Name] != "" {
					t.node = decl
				}
			}
			return true
		})
	}
}

func at(all map[string]*declared, key string) *declared {
	if all[key] == nil {
		all[key] = &declared{own: methods{}}
	}
	return all[key]
}

// fill reads what the type itself says: its methods as an interface, and what it embeds.
func (f *source) fill(t *declared, x *ast.TypeSpec, local map[string]string) {
	t.file, t.name = f, x.Name.Name
	embed := func(e ast.Expr) {
		if key := f.key(e, local); key != "" {
			t.embeds = append(t.embeds, key)
		} else {
			t.odd = true
		}
	}
	switch u := x.Type.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.StarExpr, *ast.IndexExpr:
		if x.Assign.IsValid() {
			t.alias = true
			embed(x.Type)
		}
	case *ast.StructType:
		for _, field := range u.Fields.List {
			if len(field.Names) == 0 {
				embed(field.Type)
			}
		}
	case *ast.InterfaceType:
		t.iface = true
		for _, m := range u.Methods.List {
			if ft, ok := m.Type.(*ast.FuncType); ok && len(m.Names) == 1 {
				t.own[m.Names[0].Name+f.signature(ft)] = true
			} else {
				embed(m.Type)
			}
		}
	}
}

// key names a type of this repository, "" for another one.
func (f *source) key(e ast.Expr, local map[string]string) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return f.key(x.X, local)
	case *ast.IndexExpr:
		return f.key(x.X, local)
	case *ast.Ident:
		if key := local[x.Name]; key != "" {
			return key
		}
		return f.pkg + "." + x.Name
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if at, ok := strings.CutPrefix(f.imports[id.Name], module); ok {
				return at + "." + x.Sel.Name
			}
		}
	}
	return ""
}

func (f *source) signature(ft *ast.FuncType) string { return f.tuple(ft.Params) + f.tuple(ft.Results) }

func (f *source) tuple(l *ast.FieldList) string {
	var out []string
	if l != nil {
		for _, field := range l.List {
			for range max(1, len(field.Names)) {
				out = append(out, f.typeName(field.Type))
			}
		}
	}
	return "(" + strings.Join(out, ",") + ")"
}

// typeName writes a type with the import path of each package in it.
func (f *source) typeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		if types.Universe.Lookup(x.Name) != nil {
			return x.Name
		}
		return module + f.dir + "." + x.Name
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return f.imports[id.Name] + "." + x.Sel.Name
		}
	case *ast.StarExpr:
		return "*" + f.typeName(x.X)
	case *ast.ArrayType:
		return "[]" + f.typeName(x.Elt)
	case *ast.Ellipsis:
		return "..." + f.typeName(x.Elt)
	case *ast.MapType:
		return "map[" + f.typeName(x.Key) + "]" + f.typeName(x.Value)
	case *ast.ChanType:
		return "chan " + f.typeName(x.Value)
	case *ast.FuncType:
		return "func" + f.signature(x)
	case *ast.IndexExpr:
		return f.typeName(x.X) + "[" + f.typeName(x.Index) + "]"
	case *ast.InterfaceType:
		if len(x.Methods.List) == 0 {
			return "any"
		}
	}
	return "?"
}
