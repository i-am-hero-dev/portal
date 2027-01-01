package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// leftToCI are packages whose tests make a machine slow for everybody on it, each with
// the folders in which a change that reaches them runs them all the same. When they only
// import what changed elsewhere, CI runs them and `make test-changed` does not.
//
// The tests of runnercli start 17,000 git processes. The system checks every program that
// starts, so three sessions with them at once took a Mac of 14 cores to a load of 80,
// while Go itself used few threads. It imports so much that nearly every change is one
// for it.
var leftToCI = map[string][]string{
	"internal/runnercli": {"internal/runnercli", "internal/runner"},
}

// withoutSlow leaves these out of pkgs and says so. One in also stays: its tests read a
// changed file, or it uses a module with a new version.
func withoutSlow(all []goPackage, pkgs, files []string, also map[string]bool) []string {
	for i := range all {
		p := &all[i]
		folders, slow := leftToCI[p.folder()]
		if !slow || also[p.ImportPath] || !slices.Contains(pkgs, p.ImportPath) || slices.ContainsFunc(files, func(f string) bool {
			return slices.ContainsFunc(folders, func(d string) bool { return strings.HasPrefix(f, d+"/") })
		}) {
			continue
		}
		fmt.Fprintf(os.Stderr, "testchanged: the tests of %s are left to CI, it only imports what changed\n", p.folder())
		pkgs = slices.DeleteFunc(pkgs, func(x string) bool { return x == p.ImportPath })
	}
	return pkgs
}
