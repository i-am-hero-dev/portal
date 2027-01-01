package codelimits

import (
	"bytes"
	"go/ast"
	"go/printer"
	"go/token"
	"maps"
	"path"
	"strings"
)

// offenders are the declarations that break a rule, by file.
type offenders map[string][]ast.Node

func (o offenders) counts() map[string]int {
	out := make(map[string]int, len(o))
	for p, nodes := range o {
		out[p] = len(nodes)
	}
	return out
}

// moved says of a file that its number came with its code. Git sees it as a renamed file, or
// it is new and holds only offenders that left a listed file of its folder word for word.
// It changes was: a renamed file has the number of its old name.
func (d *diff) moved(l shrinking, was, now map[string]int) (func(string) bool, error) {
	old := maps.Clone(was)
	if err := d.renamed(was); err != nil {
		return nil, err
	}
	fresh, more := map[string]bool{}, map[string]int{}
	for p, n := range now {
		more[path.Dir(p)] += n
		if n <= was[p] {
			continue
		}
		_, there, err := d.before(p)
		if err != nil {
			return nil, err
		}
		if !there {
			fresh[p] = true
		}
	}
	for p, n := range was {
		more[path.Dir(p)] -= n
	}
	if len(fresh) == 0 {
		return func(string) bool { return false }, nil
	}
	files, err := sources(d.root)
	if err != nil {
		return nil, err
	}
	base, err := d.atBase()
	if err != nil {
		return nil, err
	}
	left := departed(files, base, l.find(base), old, fresh)
	found, came := l.find(files), map[string]bool{}
	for _, f := range files {
		if fresh[f.rel] && more[f.dir] <= 0 && len(found[f.rel]) == now[f.rel] {
			came[f.rel] = left[f.dir].take(f.fset, found[f.rel])
		}
	}
	return func(p string) bool { return came[p] }, nil
}

func (d *diff) renamed(was map[string]int) error {
	raw, err := git(d.root, "diff", "--name-status", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "-M", "-z", "--diff-filter=R", d.from)
	if err != nil {
		return err
	}
	names := strings.Split(raw, "\x00")
	for i := 0; i+2 < len(names); i += 3 { // R100, the old name, the new one
		if n, ok := was[names[i+1]]; ok {
			delete(was, names[i+1])
			was[names[i+2]] = n
		}
	}
	return nil
}

// texts counts declarations by their text without comments.
type texts map[string]int

// departed are the offenders that the listed files had at the base and that are in no file of
// their folder now but the fresh ones, by folder.
func departed(files, base []*source, broke offenders, old map[string]int, fresh map[string]bool) map[string]texts {
	out := map[string]texts{}
	for p := range fresh {
		out[path.Dir(p)] = texts{}
	}
	for p := range old {
		if dir := out[path.Dir(p)]; dir != nil {
			counted := map[ast.Node]bool{} // two offenders in one function
			for _, n := range broke[p] {
				if !counted[n] {
					counted[n] = true
					dir[textOf(base[0].fset, n)]++
				}
			}
		}
	}
	for _, f := range files {
		if dir := out[f.dir]; dir != nil && !fresh[f.rel] {
			dir.add(f.fset, f.tree, -1)
		}
	}
	return out
}

func (t texts) add(fset *token.FileSet, tree *ast.File, n int) {
	for _, decl := range tree.Decls {
		if g, ok := decl.(*ast.GenDecl); ok {
			for _, sp := range g.Specs {
				t[textOf(fset, sp)] += n
			}
			continue
		}
		t[textOf(fset, decl)] += n
	}
}

// take says whether all nodes are in t, and takes them out of it.
func (t texts) take(fset *token.FileSet, nodes []ast.Node) bool {
	taken := map[ast.Node]bool{}
	for _, n := range nodes {
		if taken[n] { // two offenders in one function
			continue
		}
		taken[n] = true
		text := textOf(fset, n)
		if text == "" || t[text] <= 0 {
			return false
		}
		t[text]--
	}
	return true
}

// textOf is "" when the node cannot be written, and then it is no evidence.
func textOf(fset *token.FileSet, n ast.Node) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, n); err != nil {
		return ""
	}
	return b.String()
}
