// Command testchanged prints the Go packages whose tests a change can break:
// the changed ones and every package that imports them, also only in its tests.
// `make test-changed` runs the tests of what it prints. The change is all that
// is not on the base branch yet, committed or not.
//
// A new version of a dependency prints the packages that use it. Another change of
// go.mod, such as the go directive, prints ./..., the whole suite. A change that no Go
// test names prints nothing, and neither does one of the Makefile.
//
// With -night it prints the packages whose tests with the tag night the change calls for,
// see night.go.
//
// With -fields it prints what `go test` needs to run the storage tests that fill every field of
// the task and comment models, when the change touches them, see model.go.
//
// With -specs it prints the browser specs for the change instead, see specs.go.
//
// It does not know tests that walk the whole tree, such as a limit on the length
// of files. With -ci it prints their packages too, and the slow ones of left_to_ci.go.
// With -tree it prints only what `go test` needs to run the quick ones of them, see tree.go.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// everything is what is printed when the whole suite has to run.
const everything = "./..."

func main() {
	base, args := "origin/main", os.Args[1:]
	if slices.Equal(args, []string{"-tree"}) {
		fmt.Println(strings.Join(quickOfTree("."), "\n"))
		return
	}
	mode := ""
	if len(args) > 0 && slices.Contains([]string{"-specs", "-ci", "-night", "-fields"}, args[0]) {
		mode, args = args[0], args[1:]
	}
	if len(args) > 0 {
		base = args[0]
	}
	var pkgs []string
	var err error
	switch mode {
	case "-specs":
		if err = printSpecs(base); err == nil {
			return
		}
	case "-night":
		pkgs, err = nightOf(".", base)
	case "-fields":
		pkgs, err = fieldsOf(".", base)
	case "-ci":
		if pkgs, err = affected(".", base, true); err == nil {
			pkgs, err = withTree(".", pkgs)
		}
	default:
		pkgs, err = affected(".", base, false)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testchanged:", err)
		os.Exit(1)
	}
	if len(pkgs) == 0 && mode != "-night" && mode != "-fields" {
		fmt.Fprintln(os.Stderr, "testchanged: no other Go test sees this change")
	}
	for _, p := range pkgs {
		fmt.Println(p)
	}
}

// affected is the packages of the repository in dir to test for what changed
// since it left base. With ci also those whose tests build a changed program or read
// one of the files of the build.
func affected(dir, base string, ci bool) ([]string, error) {
	files, err := changedFiles(dir, base)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	users, all, err := usersOfChangedModules(dir, base, files)
	if err != nil {
		return nil, err
	}
	if all {
		return []string{everything}, nil
	}
	pkgs, err := listPackages(dir)
	if err != nil {
		return nil, err
	}
	if ci {
		if err = addBuilt(dir, pkgs); err != nil {
			return nil, err
		}
	}
	changed, also := map[string]bool{}, map[string]bool{}
	maps.Copy(also, users)
	for _, f := range files {
		if ofBuild(f) && !ci {
			continue
		}
		own, readers, err := seenBy(dir, f, pkgs)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(f, ".go") && !slices.ContainsFunc(pkgs, func(p goPackage) bool { return p.folder() == path.Dir(f) }) {
			// The last file of a package went away: what imported it is not known.
			return []string{everything}, nil
		}
		for _, p := range own {
			changed[p] = true
		}
		for _, p := range readers {
			also[p] = true
		}
	}
	hit := importers(pkgs, changed, also)
	if !ci {
		hit = withoutSlow(pkgs, hit, files, also)
	}
	return hit, nil
}

// ofBuild says whether the file is no part of a package: go.mod is read by itself, and
// a wrong go.sum fails the build.
func ofBuild(f string) bool {
	return f == "go.mod" || f == "go.sum" || f == "Makefile"
}

// goPackage is what `go list` says about one package.
type goPackage struct {
	ImportPath   string
	Module       struct{ Path string }
	Deps         []string // everything it imports, at any depth
	TestImports  []string // imports of its tests, one level
	XTestImports []string
	TestGoFiles  []string
	XTestGoFiles []string
}

// folder is where the package lies, from the root of the repository.
func (p *goPackage) folder() string {
	return strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, p.Module.Path), "/")
}

// listPackages reads every package of the module, the integration tests' imports too.
func listPackages(dir string) ([]goPackage, error) {
	out, err := run(dir, "go", "list", "-e", "-tags=integration", "-json=ImportPath,Module,Deps,TestImports,XTestImports,TestGoFiles,XTestGoFiles", everything)
	if err != nil {
		return nil, err
	}
	var pkgs []goPackage
	for dec := json.NewDecoder(strings.NewReader(out)); ; {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return pkgs, nil
		} else if err != nil {
			return nil, fmt.Errorf("read go list: %w", err)
		}
		pkgs = append(pkgs, p)
	}
}

// seenBy are the packages that a file belongs to, the one in the nearest folder above
// it (a template or test data lie below their package), and its readers: those whose
// tests name the file, or a folder above it, by its path. What imports a reader does
// not see the file.
func seenBy(dir, file string, pkgs []goPackage) (own, readers []string, err error) {
	for at := path.Dir(file); at != "." && len(own) == 0; at = path.Dir(at) {
		for i := range pkgs {
			if pkgs[i].folder() == at {
				own = append(own, pkgs[i].ImportPath)
			}
		}
	}
	if strings.HasSuffix(file, ".go") {
		return own, nil, nil
	}
	for i := range pkgs {
		p := &pkgs[i]
		for _, name := range slices.Concat(p.TestGoFiles, p.XTestGoFiles) {
			text, err := os.ReadFile(filepath.Join(dir, p.folder(), name)) //nolint:gosec // files of this repository
			if err != nil {
				return nil, nil, err
			}
			if names(string(text), file) {
				readers = append(readers, p.ImportPath)
				break
			}
		}
	}
	return own, readers, nil
}

// names says whether a test's text has the path of the file, or a string that
// ends with a folder above it. A folder at the root ("docs") is too common a word.
func names(text, file string) bool {
	if strings.Contains(text, file) {
		return true
	}
	for at := path.Dir(file); strings.Contains(at, "/"); at = path.Dir(at) {
		if strings.Contains(text, "/"+at+`"`) {
			return true
		}
	}
	return false
}

// importers are the changed packages and those whose code or tests import one
// of them, at any depth, and those of also, in the order of pkgs.
func importers(pkgs []goPackage, changed, also map[string]bool) []string {
	touched := map[string]bool{} // its code is changed or imports what is
	for i := range pkgs {
		p := &pkgs[i]
		touched[p.ImportPath] = changed[p.ImportPath] || slices.ContainsFunc(p.Deps, func(d string) bool { return changed[d] })
	}
	var out []string
	for i := range pkgs {
		p := &pkgs[i]
		if touched[p.ImportPath] || also[p.ImportPath] || slices.ContainsFunc(slices.Concat(p.TestImports, p.XTestImports), func(d string) bool { return touched[d] }) {
			out = append(out, p.ImportPath)
		}
	}
	return out
}
