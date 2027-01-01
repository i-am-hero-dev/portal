package joblog

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// First goes by the place in the log, Parse lists by kind.
func TestFirst(t *testing.T) {
	test := func(name, pkg string) []string {
		return []string{"--- FAIL: " + name + " (0.10s)", "    a_test.go:12: no", "FAIL\t" + pkg + "\t0.2s"}
	}
	build := []string{"# acme.example/b", "b/b.go:4:2: undefined: x", "FAIL\tacme.example/b [build failed]"}
	join := func(parts ...[]string) []string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}
	for name, c := range map[string]struct {
		log  []string
		want string
	}{
		"nothing failed":                    {[]string{"ok  \tacme.example/a\t0.1s"}, ""},
		"a test, then a build":              {join(test("TestExport", "acme.example/a"), build), "TestExport in acme.example/a"},
		"a build, then a test":              {join(build, test("TestExport", "acme.example/a")), "b/b.go:4:2"},
		"a package without a name, a test":  {join([]string{"FAIL\tacme.example/c\t0.1s"}, test("TestLater", "acme.example/a")), "acme.example/c"},
		"does not link, then a build":       {join([]string{"# acme.example/c.test", "ld: no such symbol", "FAIL\tacme.example/c [build failed]"}, build), "acme.example/c"},
		"a build, then one that needs it":   {join(build, []string{"FAIL\tacme.example/c [build failed]"}), "b/b.go:4:2"},
		"a setup, then a build":             {join([]string{"FAIL\tacme.example/c [setup failed]"}, build), "acme.example/c"},
		"a panic, then a test":              {join([]string{"panic: no", "", "goroutine 1 [running]:", "FAIL\tacme.example/c\t0.1s"}, test("TestLater", "acme.example/a")), noName + " in acme.example/c"},
		"a test cut off, then a whole one":  {join([]string{"--- FAIL: TestCut (0.10s)", "    a_test.go:1: no", "##[group]Run next", "##[endgroup]"}, test("TestLater", "acme.example/a")), "TestCut"},
		"a subtest, not the test around it": {[]string{"--- FAIL: TestAll (0.1s)", "    --- FAIL: TestAll/one (0.1s)", "        a_test.go:1: no", "FAIL\tacme.example/a\t0.1s"}, "TestAll/one in acme.example/a"},
		"with -v a test that began earlier": {[]string{"=== RUN   TestSlow", "=== RUN   TestQuick", "    a_test.go:1: no", "--- FAIL: TestQuick (0.1s)", "--- FAIL: TestSlow (0.1s)", "FAIL\tacme.example/a\t0.1s"}, "TestQuick in acme.example/a"},
	} {
		got, err := First(strings.NewReader(strings.Join(c.log, "\n") + "\n"))
		require.NoError(t, err, name)
		assert.Equal(t, c.want, got.Test, name)
	}
}
