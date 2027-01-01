package main

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// nightTag begins a test file that the check of a pull request leaves to the night: it tests
// the test servers, Docker or a whole script.
const nightTag = "//go:build night"

// nightOf are the packages whose night tests a change calls for: it touches their folder, one
// above it, or a file they name. An import, a text for people or a file of the build does not:
// these tests take minutes.
func nightOf(dir, base string) ([]string, error) {
	files, err := changedFiles(dir, base)
	if err != nil {
		return nil, err
	}
	files = slices.DeleteFunc(files, func(f string) bool { return strings.HasSuffix(f, ".md") || ofBuild(f) })
	tests, err := run(dir, "git", "ls-files", "--cached", "--others", "--exclude-standard", "-z", "*_test.go")
	if err != nil {
		return nil, err
	}
	var pkgs []string
	for test := range strings.SplitSeq(strings.TrimSuffix(tests, "\x00"), "\x00") {
		pkg := "./" + path.Dir(test)
		if slices.Contains(pkgs, pkg) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, test)) //nolint:gosec // files of this repository
		if os.IsNotExist(err) {
			continue // removed, and git does not know it yet
		}
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(string(text), nightTag) && slices.ContainsFunc(files, func(f string) bool {
			at := path.Dir(f)
			if at != "." && strings.HasPrefix(test, at+"/") {
				return true
			}
			if strings.HasSuffix(f, ".go") { // a program that they build, not a package that they import
				return strings.Contains(string(text), `../`+at+`"`)
			}
			return names(string(text), f)
		}) {
			pkgs = append(pkgs, pkg)
		}
	}
	slices.Sort(pkgs)
	return pkgs, nil
}
