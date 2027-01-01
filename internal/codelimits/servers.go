package codelimits

import (
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"
)

const (
	// serverFile lists the test files outside of storage packages whose tests need a
	// MongoDB, a Redis or another container.
	serverFile  = "internal/codelimits/server_tests.txt"
	serverCheck = "internal/codelimits/servers.go"

	serverTools = module + "pkg/dockertool"

	// The owner's one exception: the two QA walks on real Docker, at night. Only this file,
	// only with the night tag and exactly this many of its tests and helpers.
	walkFile  = "internal/runnercli/qa_docker_night_test.go"
	walkCount = 4
)

// function is a function, a method or a package variable of a test file.
type function struct {
	file  string          // empty: it is not counted
	node  ast.Node        // what is counted
	names map[string]bool // what it may use, each with its package
	on    bool            // it reaches a server
}

// calls are the functions by package and name.
type calls map[string][]*function

// onServers counts, for each test file outside of storage packages, the functions that
// start or reach a server, also through a helper of their package: a test that calls the
// helper of another file is one more, though it names no server itself.
func onServers(files []*source) offenders {
	resolve(files)
	tools, all := toolPackages(files), calls{}
	for _, f := range files {
		if !inStorage(f.dir) {
			all.read(f, tools)
		}
	}
	all.spread()
	out := offenders{}
	for _, same := range all {
		for _, fn := range same {
			if fn.on && fn.file != "" {
				out[fn.file] = append(out[fn.file], fn.node)
			}
		}
	}
	if len(out[walkFile]) == walkCount && atNight(files, walkFile) {
		delete(out, walkFile)
	}
	return out
}

func atNight(files []*source, rel string) bool {
	return slices.ContainsFunc(files, func(f *source) bool { return f.rel == rel && f.night })
}

// toolPackages are the ones that start a server, and those of helpers over them.
func toolPackages(files []*source) map[string]bool {
	tools := map[string]bool{serverTools: true, "github.com/ory/dockertest": true}
	for _, f := range files {
		if f.test || strings.HasPrefix(module+f.dir, serverTools) {
			continue
		}
		for _, at := range f.imports {
			if strings.HasPrefix(at, serverTools+"/") {
				tools[module+f.dir] = true
			}
		}
	}
	return tools
}

// read adds the functions and the package variables of a file. Those of an ordinary file are
// not counted, but who uses them in a test is.
func (c calls) read(f *source, tools map[string]bool) {
	add := func(name string, fn *function) { c[f.pkg+":"+name] = append(c[f.pkg+":"+name], fn) }
	counted := ""
	if f.test {
		counted = f.rel
	}
	for _, decl := range f.tree.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			names, on := f.uses(d, tools)
			fn := &function{counted, d, names, on}
			if d.Recv == nil {
				add(d.Name.Name, fn)
			} else {
				suite := "suite " + receiver(d.Recv)
				add(receiver(d.Recv)+"."+d.Name.Name, fn)
				if strings.HasPrefix(d.Name.Name, "Setup") { // its tests use what this made
					add(suite, &function{names: names, on: on})
				}
				if strings.HasPrefix(d.Name.Name, "Test") {
					names[f.pkg+":"+suite] = true
				}
			}
			for name, value := range assigned(d) {
				names, on := f.uses(value, tools)
				add(name, &function{names: names, on: on})
			}
		case *ast.GenDecl:
			if d.Tok != token.VAR {
				continue
			}
			for _, sp := range d.Specs {
				v, ok := sp.(*ast.ValueSpec)
				if !ok || len(v.Values) == 0 {
					continue
				}
				names, on := f.uses(v, tools)
				for i, id := range v.Names {
					fn := &function{names: names, on: on}
					if i == 0 {
						fn.file, fn.node = counted, v
					}
					add(id.Name, fn)
				}
			}
		}
	}
}

// spread marks who uses what is marked, until nothing changes.
func (c calls) spread() {
	reached := func(fn *function) bool {
		for name := range fn.names {
			for _, used := range c[name] {
				if used.on {
					return true
				}
			}
		}
		return false
	}
	for again := true; again; {
		again = false
		for _, same := range c {
			for _, fn := range same {
				if !fn.on && reached(fn) {
					fn.on, again = true, true
				}
			}
		}
	}
}

// uses returns the names in node that may be of the packages of its folder, and whether node
// starts or opens a server itself.
func (f *source) uses(node ast.Node, tools map[string]bool) (names map[string]bool, on bool) {
	own, outside := map[string]bool{}, map[string]bool{}
	on = server(f.imports["."], "Run", tools)              // a dot import hides where a name is from
	docker := f.test || server(module+f.dir, "Run", tools) // the product runs it as well
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			at := ""
			if id, ok := x.X.(*ast.Ident); ok {
				at = f.imports[id.Name]
			}
			switch {
			case at == "":
				if name := f.method(x.Sel); name != "" {
					outside[name] = true
				}
				ast.Inspect(x.X, visit)
			case at == module+f.dir: // what an export_test.go shows
				outside[f.dir+":"+x.Sel.Name] = true
			default:
				on = on || server(at, x.Sel.Name, tools)
			}
			return false
		case *ast.CallExpr:
			on = on || docker && f.runsDocker(x) || f.startsContainer(x) || f.dials(x, node)
		case *ast.Ident:
			own[x.Name] = true
		}
		return true
	}
	ast.Inspect(node, visit)
	maps.DeleteFunc(own, func(name string, _ bool) bool { return locals(node)[name] })
	for name := range own {
		outside[f.pkg+":"+name] = true
	}
	return outside, on
}

// server: name of the package at starts or needs a server. pkg/dockertool itself also has
// limits of time that tests without one use.
func server(at, name string, tools map[string]bool) bool {
	if at == serverTools {
		return strings.HasPrefix(name, "Run") || name == "SkipIfUnavailable" || name == "FromPool"
	}
	for tool := range tools {
		if at == tool || strings.HasPrefix(at, tool+"/") {
			return true
		}
	}
	return false
}
