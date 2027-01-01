package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The first line of a browser spec names the views and scripts that it checks:
//
//	// covers: internal/release/views/card* static/js/app.js
//
// A path is a file or a folder with all below it; the last part may have a *.
const (
	suiteDir = "tests/playwright"
	covers   = "// covers: "
)

func printSpecs(base string) error {
	specs, bare, shared, err := browserSpecs(".", base)
	if err != nil {
		return err
	}
	for _, f := range shared {
		fmt.Fprintf(os.Stderr, "testchanged: every spec uses %s, the nightly run has them\n", f)
	}
	for _, f := range bare {
		fmt.Fprintln(os.Stderr, "testchanged: no browser spec covers", f)
	}
	if len(specs) == 0 {
		fmt.Fprintln(os.Stderr, "testchanged: no browser spec for this change")
	}
	for _, s := range specs {
		fmt.Println(s)
	}
	return nil
}

// browserSpecs are the specs for what changed since base, the changed views that no spec
// covers, and the changed files that every spec uses. A changed spec runs itself.
func browserSpecs(dir, base string) (specs, bare, shared []string, err error) {
	files, err := changedFiles(dir, base)
	if err != nil {
		return nil, nil, nil, err
	}
	found, err := filepath.Glob(filepath.Join(dir, suiteDir, "tests", "*.spec.ts"))
	if err != nil || len(found) == 0 {
		return nil, nil, nil, errors.Join(errors.New("no browser specs in "+suiteDir), err)
	}
	paths := map[string][]string{}
	for _, f := range found {
		text, err := os.ReadFile(f) //nolint:gosec // files of this repository
		if err != nil {
			return nil, nil, nil, err
		}
		first, _, _ := strings.Cut(string(text), "\n")
		list, _ := strings.CutPrefix(first, covers)
		if list == first {
			list = ""
		}
		paths["tests/"+filepath.Base(f)] = strings.Fields(list)
	}
	run := map[string]bool{}
	for _, f := range files {
		in, ofSuite := strings.CutPrefix(f, suiteDir+"/")
		if _, isSpec := paths[in]; ofSuite && isSpec {
			run[in] = true
			continue
		}
		if ofSuite && (path.Dir(in) == "." || strings.HasPrefix(in, "tests/") && !strings.HasSuffix(in, ".spec.ts")) {
			shared = append(shared, f)
			continue
		}
		hit := false
		for s, list := range paths {
			if slices.ContainsFunc(list, func(p string) bool { return under(p, f) }) {
				run[s], hit = true, true
			}
		}
		if !hit && isView(f) {
			bare = append(bare, f)
		}
	}
	for s := range run {
		specs = append(specs, s)
	}
	slices.Sort(specs)
	return specs, bare, shared, nil
}

// under says whether the pattern is the file or a folder above it. A test of the views
// themselves is no change of a page.
func under(pattern, file string) bool {
	if strings.HasSuffix(file, "_test.go") {
		return false
	}
	for at := file; at != "."; at = path.Dir(at) {
		if ok, err := path.Match(pattern, at); err == nil && ok {
			return true
		}
	}
	return false
}

// isView is a template, a style sheet or a script of the pages.
func isView(f string) bool {
	return strings.HasSuffix(f, ".templ") || strings.HasSuffix(f, ".css") || strings.HasPrefix(f, "static/js/")
}
