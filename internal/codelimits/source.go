package codelimits

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// module is the import path of this repository.
const module = "iamhero.dev/"

// source is one Go file, parsed whatever its build tags say.
type source struct {
	rel     string // from the root of the repository
	dir     string
	pkg     string // the folder, with _test for the package of outside tests
	test    bool
	night   bool // its first line keeps it out of the check of a pull request
	tree    *ast.File
	fset    *token.FileSet
	info    *types.Info // of its package, see resolve
	binds   *types.Info // of its package with the types, see follow
	own     *types.Info // of this file alone, see alone
	load    *loader
	imports map[string]string // the name in this file: the import path
}

// inStorage: only the packages that hold the storage code may talk to a real database.
func inStorage(dir string) bool { return slices.Contains(strings.Split(dir, "/"), "storage") }

// sources parses the hand-written Go files below root.
func sources(root string) ([]*source, error) {
	var out []*source
	fset := token.NewFileSet()
	err := walk(root, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(d.Name()) || d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !handWritten(rel) {
			return nil
		}
		text, err := readFile(root, rel)
		if err != nil {
			return err
		}
		f, err := parse(fset, rel, text)
		if err != nil {
			return err
		}
		out = append(out, f)
		return nil
	})
	load(out)
	return out, err
}

// parse reads one file; rel is its path from the root, with slashes.
func parse(fset *token.FileSet, rel string, text []byte) (*source, error) {
	tree, err := parser.ParseFile(fset, rel, text, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	f := &source{rel: rel, dir: path.Dir(rel), test: strings.HasSuffix(rel, "_test.go"), tree: tree, fset: fset, imports: map[string]string{}}
	f.night = strings.HasPrefix(string(text), "//go:build night\n")
	f.pkg = f.dir
	if strings.HasSuffix(tree.Name.Name, "_test") {
		f.pkg += "_test"
	}
	for _, im := range tree.Imports {
		at, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			return nil, err
		}
		name := path.Base(at)
		if len(name) > 1 && name[0] == 'v' && strings.Trim(name[1:], "0123456789") == "" {
			name = path.Base(path.Dir(at)) // example.com/tool/v3
		}
		name = strings.TrimPrefix(name, "go-") // go-redis is package redis
		if im.Name != nil {
			name = im.Name.Name
		}
		f.imports[name] = at
	}
	return f, nil
}

// Tests names the test files outside of storage packages that got another test on a real
// server, or another hand-written fake of a storage.
func Tests(root string) ([]string, error) {
	files, err := sources(root)
	if err != nil {
		return nil, err
	}
	out, err := lists[1].against(root, onServers(files).counts(), "tests and helpers on a real server")
	if err != nil {
		return nil, err
	}
	more, err := lists[2].against(root, fakes(files).counts(), "hand-written fakes of a storage")
	return append(out, more...), err
}
