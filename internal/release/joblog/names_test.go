package joblog

import (
	"fmt"
	"hash/maphash"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func namesOf(t *testing.T, log string) []string {
	t.Helper()
	got, err := Names(strings.NewReader(log))
	require.NoError(t, err)
	return got
}

// Below the limits Names has the tests of Parse, whatever way they failed.
func TestNames_AreThoseOfParse(t *testing.T) {
	const compiler, step = "# acme.example/c\nc.go:5:3: undefined: x\n", "##[group]Run make other\n##[endgroup]\n"
	const failed = "--- FAIL: TestA (0.1s)\n    a_test.go:1: no\n--- FAIL: TestB (0.1s)\nFAIL\tacme.example/a\t0.1s\n"
	for name, c := range map[string]struct {
		log  string
		want []string
	}{
		"tests":                           {failed + failed, []string{"TestA in acme.example/a", "TestB in acme.example/a"}},
		"output of a package that passed": {"--- FAIL: TestIn (0.1s)\n--- FAIL: TestIn2 (0.1s)\na.go:1:1: x\nb.go:1:1: x\nok  \tacme.example/b\t0.1s\n" + failed, []string{"TestA in acme.example/a", "TestB in acme.example/a"}},
		"a compiler and what needs it":    {"FAIL\tacme.example/z [build failed]\n" + compiler + failed, []string{"c.go:5:3", "TestA in acme.example/a", "TestB in acme.example/a"}},
		"packages without a test":         {"FAIL\tacme.example/z [build failed]\nFAIL\tacme.example/y [setup failed]\nFAIL\tacme.example/x\t0.1s\n", []string{"acme.example/z", "acme.example/y", "acme.example/x"}},
		"errors of a linter":              {"a.go:1:1: x\nb.go:1:1: x\na.go:1:1: y\n", []string{"a.go:1:1", "b.go:1:1"}},
		"subtests":                        {"--- FAIL: TestA (0.1s)\n    --- FAIL: TestA/x (0.1s)\n    --- FAIL: TestA/y (0.1s)\nFAIL\tacme.example/a\t0.1s\n", []string{"TestA/x in acme.example/a", "TestA/y in acme.example/a"}},
		"a test with an error, subtests":  {"--- FAIL: TestA (0.1s)\n    a_test.go:1: no\n    --- FAIL: TestA/x (0.1s)\nFAIL\tacme.example/a\t0.1s\n", []string{"TestA in acme.example/a", "TestA/x in acme.example/a"}},
		"a panic names its test":          {"--- FAIL: TestB (0.1s)\n    a_test.go:1: no\npanic: late\nrunning tests:\n\t\tTestSlow (1s)\nFAIL\tacme.example/a\t0.1s\n", []string{"TestB in acme.example/a", "TestSlow in acme.example/a"}},
		"a cut step that is repeated":     {"--- FAIL: TestA (0.1s)\n    a_test.go:1: no\n--- FAIL: TestB (0.1s)\n--- FAIL: TestC (0.1s)\n" + step + failed, []string{"TestC", "TestA in acme.example/a", "TestB in acme.example/a"}},
		"a cut step with another error":   {"--- FAIL: TestA (0.1s)\n    a_test.go:1: other\n" + step + failed, []string{"TestA", "TestA in acme.example/a", "TestB in acme.example/a"}},
		"the log ends in a package":       {"--- FAIL: TestA (0.1s)\n--- FAIL: TestB (0.1s)\npanic: x\n", []string{"TestA", "TestB"}},
		"a browser":                       {"Running 1 test using 1 worker\n  1 failed\n    tests/a.spec.ts:9:5 › a test\n" + failed, []string{"TestA in acme.example/a", "TestB in acme.example/a", "tests/a.spec.ts:9:5 › a test"}},
		"nothing":                         {"ok  \tacme.example/a\t0.1s\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := namesOf(t, c.log)
			assert.Equal(t, c.want, got)
			all, err := Parse(strings.NewReader(c.log))
			require.NoError(t, err)
			seen := map[string]bool{}
			for _, f := range all.Failures {
				seen[f.Test] = true
			}
			assert.Len(t, seen, len(got))
			for _, n := range got {
				assert.True(t, seen[n], n)
			}
		})
	}
}

// The limits of Parse hide no failure of any kind.
func TestNames_NoLimit(t *testing.T) {
	const n = 3 * maxKept
	for name, log := range map[string]string{
		"tests of a package":   repeated(n, "--- FAIL: Test%d (0.1s)") + "FAIL\tacme.example/a\t0.1s\n",
		"tests of a cut step":  repeated(n, "--- FAIL: Test%d (0.1s)"),
		"tests with -v":        repeated(n, "=== RUN   Test%d") + repeated(n, "--- FAIL: Test%d (0.1s)") + "FAIL\tacme.example/a\t0.1s\n",
		"packages":             repeated(n, "FAIL\tacme.example/a%d\t0.1s"),
		"unbuilt packages":     repeated(n, "FAIL\tacme.example/a%d [build failed]"),
		"compiler":             "# acme.example/a\n" + repeated(n, "a.go:%d:1: x"),
		"linter":               repeated(n, "a.go:%d:1: x"),
		"panics":               strings.ReplaceAll(repeated(n, "panic: x;FAIL\tacme.example/a%d\t0.1s"), ";", "\n"),
		"after many of a test": strings.Repeat("--- FAIL: TestSame (0.1s)\n", n) + repeated(n-1, "--- FAIL: Test%d (0.1s)"),
	} {
		assert.Len(t, namesOf(t, log), n, name)
	}
}

// A test that fails again and again is kept once, and so is the name of its package.
func TestNames_ARepeatedTestIsKeptOnce(t *testing.T) {
	const times = 100_000
	for name, failed := range map[string]string{
		"one error":       strings.Repeat("--- FAIL: TestA (0.1s)\n    a_test.go:1: no\n", times),
		"an error a time": strings.ReplaceAll(repeated(times, "--- FAIL: TestA (0.1s);    a_test.go:1: no %d"), ";", "\n"),
	} {
		read := func(pkg string) uint64 {
			log := failed + "FAIL\t" + pkg + "\t0.1s\n"
			return allocated(func() { require.Len(t, namesOf(t, log), 1) })
		}
		short, long := read("a"), read(strings.Repeat("a", 8000))
		assert.Less(t, float64(long)-float64(short), 10e6, name)
	}

	n, g := names{seed: maphash.MakeSeed()}, &goTests{}
	for i := range 3 * maxKept {
		for _, l := range []string{"--- FAIL: TestA (0.1s)", fmt.Sprintf("    a_test.go:1: no %d", i%2)} {
			g.line(l)
			n.take(g)
		}
	}
	assert.Len(t, g.now, 1)
	assert.Len(t, n.now, 2, "one for each error")
}
