package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// ofTree are the packages with a test that walks the whole repository, such as the limit
// on the length of a file. Any change can break one and none of them imports what it
// checks, so the check of a pull request always runs them (-ci).
//
// `make test-changed` runs the tests named here (-tree), whatever the change is. Name one
// that needs less than about 2 seconds, starts no container, and opens what it reads itself:
// Go's cache does not see what a program that it starts has read.
var ofTree = map[string][]string{
	"cmd/waiter":                       nil, // the largest program to link
	"internal/codelimits":              nil, // the command before the tests checks the same
	"internal/epicqa/service":          {"TestGate_EveryTaskServiceHasIt"},
	"internal/demo":                    {"TestEveryCollectionIsClassified"},
	"internal/live":                    {"TestEveryPublishedEventIsATopic", "TestEveryInboxInsertIsAnnounced"},
	"internal/shared/views/components": {"TestTemplates_NoInlineScriptCode"},
	"internal/tasktier/wire":           {"TestTierFileReader_IsBuiltOnlyInTheWaiter"},
	"pkg/dockertool":                   {"TestSharedMongo_EveryPackageStopsIt", "TestRequestLimit_EveryAppTestNamesOne"},
	"pkg/logctx":                       {"TestRequestPathLogsThroughL"},
	"pkg/testfiles":                    {"TestPrograms_EveryPackageThatRunsOneReadsThem", "TestProgramsScript_HasEveryProgramThatIsStarted"},
	"scripts": {
		"TestNothingTellsAnAgentToLint", "TestNothingTellsAnAgentToPushToMain",
		"TestOwnerHands_NoTextAsksForACommand", "TestSharedFiles_AreNotInOnePlaceAgain",
		"TestNight_EveryFileIsNamedWithItsReason",
	},
	"scripts/testchanged": {
		"TestBrowserSpecs_TheirPathsExist", "TestOfTree_HasEveryPackageThatWalksTheRepository",
		"TestOfTree_NamesTestsThatExist", "TestSeenBy_APathFromAConstantIsNamedToo",
	},
}

// quickOfTree are the arguments for `go test` that run the tests named in ofTree.
func quickOfTree(dir string) []string {
	var names, folders []string
	for _, folder := range inTree(dir) {
		if quick := ofTree[folder]; len(quick) > 0 {
			names, folders = append(names, quick...), append(folders, "./"+folder)
		}
	}
	return append([]string{"-run=^(" + strings.Join(names, "|") + ")$"}, folders...)
}

// program is how a test names a program of this repository that it builds or runs.
var program = regexp.MustCompile(`"(?:\.\./)+(cmd/[a-z-]+)"`)

// addBuilt counts a program that a package's tests build among what they import.
func addBuilt(dir string, pkgs []goPackage) error {
	for i := range pkgs {
		p := &pkgs[i]
		for _, name := range slices.Concat(p.TestGoFiles, p.XTestGoFiles) {
			text, err := os.ReadFile(filepath.Join(dir, p.folder(), name)) //nolint:gosec // files of this repository
			if err != nil {
				return err
			}
			for _, m := range program.FindAllStringSubmatch(string(text), -1) {
				p.TestImports = append(p.TestImports, p.Module.Path+"/"+m[1])
			}
		}
	}
	return nil
}

// inTree are those of ofTree that have a test here: the open-source tree has not all of them.
func inTree(dir string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(ofTree)), func(folder string) bool {
		tests, err := filepath.Glob(filepath.Join(dir, folder, "*_test.go"))
		return err != nil || len(tests) == 0
	})
}

// withTree adds the packages of ofTree to those that a change touches.
func withTree(dir string, pkgs []string) ([]string, error) {
	if slices.Contains(pkgs, everything) {
		return pkgs, nil
	}
	args := []string{"list", "-tags=integration"}
	for _, folder := range inTree(dir) {
		args = append(args, "./"+folder)
	}
	out, err := run(dir, "go", args...)
	if err != nil {
		return nil, err
	}
	for p := range strings.FieldsSeq(out) {
		if !slices.Contains(pkgs, p) {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, nil
}
