package main

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithTree(t *testing.T) {
	const root = "../.."
	got, err := withTree(root, []string{"iamhero.dev/internal/live"})
	require.NoError(t, err)
	assert.Len(t, got, len(inTree(root)), "one that the change touches is there once")
	assert.Contains(t, got, "iamhero.dev/internal/codelimits")

	if _, err := os.Stat(filepath.Join(root, "plugin")); err == nil { // the open-source tree has none
		assert.Equal(t, slices.Sorted(maps.Keys(ofTree)), inTree(root), "a package that moved has to move here too")
	}

	got, err = withTree(root, []string{everything})
	require.NoError(t, err)
	assert.Equal(t, []string{everything}, got)
}

// A new test that walks the repository runs in the check of a pull request.
func TestOfTree_HasEveryPackageThatWalksTheRepository(t *testing.T) {
	above, found := regexp.MustCompile(`"\.\.(/|")`), 0
	eachTest(t, func(folder, file, text string) {
		if strings.Contains(text, "filepath.WalkDir(") && above.MatchString(text) {
			found++
			assert.Contains(t, ofTree, folder, "%s walks the repository: add the package, and the name of the test when it is quick", file)
		}
	})
	assert.Positive(t, found)
}

// A name that is gone would run nothing and say nothing.
func TestOfTree_NamesTestsThatExist(t *testing.T) {
	want, found := 0, map[string]bool{}
	for _, folder := range inTree("../..") {
		want += len(ofTree[folder])
	}
	eachTest(t, func(folder, _, text string) {
		for _, name := range ofTree[folder] {
			if strings.Contains(text, "\nfunc "+name+"(t *testing.T) {") {
				found[folder+" "+name] = true
				assert.False(t, strings.HasPrefix(text, "//go:build "), "%s would not run", name)
			}
		}
	})
	assert.Len(t, found, want, "found only %v", slices.Sorted(maps.Keys(found)))
}

// What a session runs besides the packages of its change: the quick tests by name. The
// packages with only slow ones are not there.
func TestQuickOfTree(t *testing.T) {
	got := quickOfTree("../..")
	want := []string{
		"./internal/demo", "./internal/epicqa/service", "./internal/live", "./internal/shared/views/components", "./internal/tasktier/wire",
		"./pkg/dockertool", "./pkg/logctx", "./pkg/testfiles", "./scripts", "./scripts/testchanged",
	}
	_, err := os.Stat("../../plugin")
	private := !os.IsNotExist(err)
	if !private { // the open-source tree has no tests in scripts
		want = slices.DeleteFunc(want, func(folder string) bool { return folder == "./scripts" })
	}
	assert.Equal(t, want, got[1:])
	run := regexp.MustCompile(strings.TrimPrefix(got[0], "-run="))
	for name, want := range map[string]bool{
		"TestRequestPathLogsThroughL":            true,
		"TestSharedMongo_EveryPackageStopsIt":    true,
		"TestSharedFiles_AreNotInOnePlaceAgain":  private,
		"TestSharedFiles_AreNotInOnePlaceAgainX": false,
		"TestTakeSlot":                           false, // of pkg/dockertool, 1.5 s
		"TestReset_IsIdempotent":                 false, // of internal/demo, needs MongoDB
		"TestWithTestServers_AJobHasItsOwn":      false, // of scripts, starts containers
	} {
		assert.Equal(t, want, run.MatchString(name), name)
	}
}

// A change of a file finds its readers by the path in their text. A test that makes the path
// from a constant has to name the file as well.
func TestSeenBy_APathFromAConstantIsNamedToo(t *testing.T) {
	files := map[string]string{
		"internal/prpolicy/prpolicy_test.go":             ".iamhero/pull-requests.yaml",
		"internal/release/refresh/not_in_deploy_test.go": ".iamhero/release.yaml",
		"internal/runnercli/browser_spec_test.go":        "docker-compose-ui.yaml",
		"internal/runnercli/gateway_image_test.go":       "go.mod", // read by itself, see gomod.go
		"internal/runnercli/leftovers_test.go":           "",       // no file of this repository
		"internal/runnercli/test_end_test.go":            "",       // no file of this repository
	}
	made := regexp.MustCompile(`"(\.\./)+" ?\+|filepath\.Join\(("\.\.", )+[A-Za-z.]+\)`)
	found := map[string]string{}
	eachTest(t, func(folder, file, text string) {
		if _, whole := ofTree[folder]; !whole && made.MatchString(text) {
			found[file] = files[file]
			assert.Contains(t, text, files[file], file)
		}
	})
	assert.Equal(t, files, found, "name the file in the test, then add the test here")
}

// eachTest calls do for every test file of the repository.
func eachTest(t *testing.T, do func(folder, file, text string)) {
	t.Helper()
	const root = "../.."
	for _, top := range []string{"cmd", "internal", "pkg", "plugin", "scripts"} {
		if _, err := os.Stat(filepath.Join(root, top)); top == "plugin" && os.IsNotExist(err) {
			continue // not part of the open-source tree
		}
		require.NoError(t, filepath.WalkDir(filepath.Join(root, top), func(p string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(p, "_test.go") {
				return err
			}
			text, err := os.ReadFile(p) //nolint:gosec // files of this repository
			if err != nil {
				return err
			}
			file, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			do(filepath.Dir(file), file, string(text))
			return nil
		}))
	}
}
