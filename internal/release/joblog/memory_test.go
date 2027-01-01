package joblog

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// allocated is how many bytes f takes, those that are free again included.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// notCopied checks that reading n lines after an error takes about the same with an error of
// long parts as with one of short parts. Only the difference tells: regexp takes far more
// than the parser does, and with the race detector a random amount, as its pools drop
// buffers then. That moves the difference by about 5 MB, a copy for each line by over 100.
func notCopied(t *testing.T, n, parts int, read func(part string) uint64) {
	t.Helper()
	const size = maxLine - 100
	short, long := read("x"), read(strings.Repeat("x", size))
	assert.Less(t, float64(long)-float64(short), float64(n*parts*size)/4, "a copy for each line takes four times that")
}

// A log can name one test on thousands of lines. Its long error is not copied for each.
func TestParse_ALongErrorOfATestNamedOftenIsKeptOnce(t *testing.T) {
	const test, times = "tests/cart.spec.ts:9:5 › a test", 4000
	for name, c := range map[string]struct{ before, line string }{
		"listed as failed":                {"  1 failed\n", "    " + test + "\n"},
		"crossed in a run without an end": {"", "  ✘  1 " + test + " (4.0s)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			notCopied(t, times, 4, func(text string) uint64 {
				head := "  1) " + test + "\n    Error: " + text + "\n    Locator: " + text + "\n    Expected: " + text + "\n    Received: " + text + "\n"
				log := head + c.before + strings.Repeat(c.line, times)
				return allocated(func() {
					got, err := Parse(strings.NewReader(log))
					require.NoError(t, err)
					require.Len(t, got.Failures, 1)
					assert.Equal(t, test, got.Failures[0].Test)
					assert.Zero(t, got.More)
				})
			})
		})
	}
}

// What a log repeats without an end is kept up to a limit, and the rest is counted.
func TestParse_ListsHaveALimit(t *testing.T) {
	const n = 100_000
	for name, c := range map[string]struct {
		line func(i int) string
		kept func(g *goTests) int
		more int
	}{
		"started tests": {func(i int) string { return fmt.Sprintf("=== RUN   Test%d\n", i) }, func(g *goTests) int { return len(g.verbose) }, 0},
		"panics": {
			func(i int) string { return fmt.Sprintf("panic: %d\nFAIL\tacme.example/a%d\n", i, i) },
			func(g *goTests) int { return len(g.done) + len(g.packages) }, n - MaxFailures,
		},
		"failed tests": {
			func(i int) string { return fmt.Sprintf("--- FAIL: TestA (0.00s)\nFAIL\tacme.example/a%d\n", i) },
			func(g *goTests) int { return len(g.done) + len(g.packages) }, n - MaxFailures,
		},
		"failed packages": {func(i int) string { return fmt.Sprintf("FAIL\tacme.example/a%d\n", i) }, func(g *goTests) int { return len(g.packages) }, n - MaxFailures},
	} {
		t.Run(name, func(t *testing.T) {
			var log strings.Builder
			for i := range n {
				log.WriteString(c.line(i))
			}
			got, err := Parse(strings.NewReader(log.String()))
			require.NoError(t, err)
			assert.Equal(t, c.more, got.More)

			g := &goTests{}
			for l := range strings.Lines(log.String()) {
				g.line(strings.TrimSuffix(l, "\n"))
			}
			assert.Equal(t, maxKept, c.kept(g))
		})
	}
}

func TestParse_ManyProblemsOfTheJob(t *testing.T) {
	var log strings.Builder
	for i := range maxKept + 5 {
		fmt.Fprintf(&log, "##[error]No space left on %d\n", i)
	}
	log.WriteString(strings.Repeat("##[error]No space left on 0\n", 5))
	got, err := Parse(strings.NewReader(log.String()))
	require.NoError(t, err)
	assert.Equal(t, model.Failure{Test: "the job", Error: "No space left on 0"}, got.Failures[0])
	assert.Equal(t, maxKept+5-MaxFailures, got.More)
}

// full is a reader that keeps no more failing tests. The last one has the error err.
func full(err string) *goTests {
	g := &goTests{}
	for i := range maxKept {
		g.line(fmt.Sprintf("--- FAIL: Test%d (0.00s)", i))
	}
	if err != "" {
		g.line("    a_test.go:5: " + err)
	}
	return g
}

// A panic only asks whether the test before it has an error. The error is not joined for that.
func TestGoTests_ManyPanicsAfterALongError(t *testing.T) {
	const times = 10_000
	notCopied(t, times, 2, func(text string) uint64 {
		g := full(text)
		g.line("    a_test.go:6: " + text)
		return allocated(func() {
			for range times {
				g.line("panic: x")
			}
		})
	})
}

// What was left out counts when its package fails, its step ends or the log ends, and its
// panic is not given to the test before it.
func TestGoTests_WhatWasLeftOutIsCounted(t *testing.T) {
	for name, end := range map[string]string{"the package fails": "FAIL\tacme.example/a\t0.1s", "the step ends": "##[group]Run make other", "the log ends": ""} {
		t.Run(name, func(t *testing.T) {
			var log strings.Builder
			for i := range maxKept + 1 {
				fmt.Fprintf(&log, "--- FAIL: Test%d (0.00s)\n", i)
			}
			got, err := Parse(strings.NewReader(log.String() + "panic: boom\n" + end))
			require.NoError(t, err)
			assert.Equal(t, maxKept+1-MaxFailures, got.More)
		})
	}
	g := full("")
	g.line("--- FAIL: TestLast (0.00s)")
	g.line("panic: boom")
	assert.True(t, g.now[maxKept-1].wordless())
}

// repeated is a log of n lines, each made with its number.
func repeated(n int, line string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, line+"\n", i)
	}
	return b.String()
}

// What is left out counts only when it would have been a failure, had it been kept.
func TestParse_MoreCountsOnlyFailures(t *testing.T) {
	const over = maxKept + 5
	const compiler = "# acme.example/a\n./a.go:5:3: undefined: x\n"
	unbuilt := repeated(over, "FAIL\tacme.example/a%d [build failed]")
	lookalikes := repeated(over, "gen.go:%d:1: bad input")
	for name, c := range map[string]struct {
		log         string
		first, more int
	}{
		"packages that do not build":                                          {unbuilt, MaxFailures, over - MaxFailures},
		"the error of the compiler before them":                               {compiler + unbuilt, 1, 0},
		"the error of the compiler after them":                                {unbuilt + compiler, 1, 0},
		"lookalikes in a package that passed":                                 {lookalikes + "ok  \tacme.example/b\t0.1s", 0, 0},
		"lookalikes in a package that failed":                                 {lookalikes + "--- FAIL: TestA (0.00s)\nFAIL\tacme.example/b\t0.1s", 1, 0},
		"lookalikes after an error of the compiler and a package that passed": {compiler + "ok  \tacme.example/b\t0.1s\n" + lookalikes + "ok  \tacme.example/c\t0.1s", 1, 0},
		"errors of the compiler":                                              {"# acme.example/a\n" + lookalikes, MaxFailures, over - MaxFailures},
		"lookalikes and no package":                                           {lookalikes, MaxFailures, over - MaxFailures},
		"the error of the compiler after lookalikes":                          {lookalikes + compiler + "ok  \tacme.example/b\t0.1s", 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(c.log))
			require.NoError(t, err)
			assert.Len(t, got.Failures, c.first)
			assert.Equal(t, c.more, got.More)
		})
	}
}

// Beyond the limit, too, what looks like a failure in a package that passed is none, and a
// started test that was not kept still has its name when it fails.
func TestGoTests_BeyondTheLimit(t *testing.T) {
	g := full("")
	g.line("FAIL\tacme.example/a\t0.1s")
	for _, l := range []string{"--- FAIL: TestInside (0.00s)", "panic: of a program under test", "ok  \tacme.example/b\t0.1s"} {
		g.line(l)
	}
	assert.Zero(t, g.leftOut())
	for _, l := range []string{"--- FAIL: TestLast (0.00s)", "panic: boom", "FAIL\tacme.example/c\t0.1s"} {
		g.line(l)
	}
	assert.Equal(t, 1, g.leftOut(), "a test and its panic are one failure")
	assert.Empty(t, g.packages, "the package named its test")

	g = &goTests{}
	for i := range maxKept + 1 {
		g.line(fmt.Sprintf("=== RUN   Test%d", i))
	}
	g.line("    a_test.go:5: no")
	g.line(fmt.Sprintf("--- FAIL: Test%d (0.00s)", maxKept))
	g.line("FAIL\tacme.example/a\t0.1s")
	assert.Equal(t, []model.Failure{{Test: fmt.Sprintf("Test%d in acme.example/a", maxKept)}}, plainly(g.failures()))
}
