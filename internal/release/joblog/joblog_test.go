package joblog

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// stamped is a log as GitHub gives it: a time before each line.
func stamped(lines ...string) string {
	var b strings.Builder
	b.WriteString("\ufeff")
	for _, l := range lines {
		b.WriteString("2026-01-02T03:04:05.1234567Z " + l + "\n")
	}
	return b.String()
}

func TestParse_WhatFailed(t *testing.T) {
	const spec = "[signed-in] › tests/cart.spec.ts:9:5 › the cart keeps its items"
	const other = "[signed-in] › tests/cart.spec.ts:20:5 › the total is right"
	const plain, plainToo = "tests/cart.spec.ts:9:5 › the cart keeps its items", "tests/cart.spec.ts:20:5 › the total › is right"
	for name, c := range map[string]struct {
		log  []string
		want []model.Failure
	}{
		"testify, among the logs of the package": {
			log: []string{
				"2026/01/02 03:04:05 INFO a line of the program", "--- FAIL: TestCart (0.10s)", "    cart_test.go:10: a note", "    cart_test.go:12: ",
				"        \tError Trace:\tacme.example/shop/cart_test.go:12", "        \tError:      \tNot equal: ", "        \t            \texpected: 1", "        \t            \tactual  : 2",
				"        \tTest:       \tTestCart", "        \tMessages:   \tone item", "    cart_test.go:13: ", "        \tError:      \tthe second one", "FAIL", "FAIL\tacme.example/shop\t0.2s",
			},
			want: []model.Failure{{Test: "TestCart in acme.example/shop", Error: "cart_test.go:12: Not equal: expected: 1 actual : 2 (one item)"}},
		},
		"the testing package": {
			log:  []string{"--- FAIL: TestA (0.00s)", "    a_test.go:5: got 1", "    a_test.go:6: want 2", "FAIL\tacme.example/a\t0.1s"},
			want: []model.Failure{{Test: "TestA in acme.example/a", Error: "a_test.go:5: got 1; a_test.go:6: want 2"}},
		},
		"only the subtest that failed": {
			log:  []string{"--- FAIL: TestA (0.00s)", "    --- FAIL: TestA/empty (0.00s)", "        a_test.go:5: no", "FAIL\tacme.example/a\t0.1s"},
			want: []model.Failure{{Test: "TestA/empty in acme.example/a", Error: "a_test.go:5: no"}},
		},
		"one name in two packages, and a report that repeats both": {
			log: []string{
				"--- FAIL: TestA (0.00s)", "FAIL\tacme.example/a\t0.1s", "ok  \tacme.example/c\t0.1s", "--- FAIL: TestA (0.00s)", "FAIL\tacme.example/b\t0.1s",
				"## tests", "FAIL acme.example/a 0.1s", "--- FAIL: TestA (0.00s)", "--- FAIL: TestA (0.00s)",
			},
			want: []model.Failure{{Test: "TestA in acme.example/a"}, {Test: "TestA in acme.example/b"}},
		},
		"a panic":        {log: []string{"--- FAIL: TestA (0.00s)", "panic: boom [recovered]", "\tpanic: boom", "", "goroutine 7 [running]:", "FAIL\tacme.example/a\t0.1s"}, want: []model.Failure{{Test: "TestA in acme.example/a", Error: "panic: boom [recovered]"}}},
		"out of time":    {log: []string{"panic: test timed out after 10m0s", "\trunning tests:", "\t\tTestSlow (9m59s)", "", "FAIL\tacme.example/a\t600.1s"}, want: []model.Failure{{Test: "TestSlow in acme.example/a", Error: "panic: test timed out after 10m0s"}}},
		"does not build": {log: []string{"# acme.example/a", "a/a.go:3:2: undefined: b", "FAIL\tacme.example/a [build failed]"}, want: []model.Failure{{Test: "a/a.go:3:2", Error: "undefined: b"}}},
		"does not build, with the marks of setup-go": {
			log:  []string{"# acme.example/a", "##[error]a/a.go:3:2: undefined: b", "FAIL\tacme.example/a [build failed]"},
			want: []model.Failure{{Test: "a/a.go:3:2", Error: "undefined: b"}},
		},
		"a message with the marks of setup-go": {
			log:  []string{"--- FAIL: TestA (0.00s)", "##[error]    a_test.go:5: no b.go", "FAIL\tacme.example/a\t0.1s"},
			want: []model.Failure{{Test: "TestA in acme.example/a", Error: "a_test.go:5: no b.go"}},
		},
		"with -v": {
			log: []string{
				"=== RUN   TestOK", "    a_test.go:3: fine", "--- PASS: TestOK (0.00s)", "=== RUN   TestA", "=== RUN   TestA/x", "    a_test.go:5: no", "--- FAIL: TestA (0.00s)", "    --- FAIL: TestA/x (0.00s)",
				"FAIL\tacme.example/a\t0.1s",
			},
			want: []model.Failure{{Test: "TestA/x in acme.example/a", Error: "a_test.go:5: no"}},
		},
		"a linter":                     {log: []string{"a/a.go:3:2: too long (lll)"}, want: []model.Failure{{Test: "a/a.go:3:2", Error: "too long (lll)"}}},
		"a package without a test":     {log: []string{"FAIL\tacme.example/a\t0.1s"}, want: []model.Failure{{Test: "acme.example/a", Error: noFailure}}},
		"output of a test that passed": {log: []string{"--- FAIL: TestInside (0.00s)", "panic: of a program under test", "gen.go:3:1: bad input", "ok  \tacme.example/a\t0.1s"}},
		"one name in two steps, the first of which was cut off": {
			log: []string{
				"--- FAIL: TestCart (0.00s)", "    a_test.go:5: first", "##[group]Run ./again", "##[endgroup]", "--- FAIL: TestCart (0.00s)", "    b_test.go:9: second", "FAIL\tacme.example/b\t0.1s",
				"##[group]Run ./report", "##[endgroup]", "--- FAIL: TestCart (0.00s)", "    b_test.go:9: second", "--- FAIL: TestCart (0.00s)",
			},
			want: []model.Failure{{Test: "TestCart in acme.example/b", Error: "b_test.go:9: second"}, {Test: "TestCart", Error: "a_test.go:5: first"}},
		},
		"the log ends too early": {log: []string{"--- FAIL: TestA (0.00s)", "    a_test.go:5: no"}, want: []model.Failure{{Test: "TestA", Error: "a_test.go:5: no"}}},
		"Playwright, not what passed on the second try": {
			log: []string{
				"  ✘  1 " + spec + " (4.0s)", "  ✘  2 " + spec + " (retry #1) (4.0s)", "  ✘  3 " + other + " (2.0s)", "  ✓  4 " + other + " (retry #1) (2.0s)",
				"  1) " + spec + " ────", "", "    Error: the list", "", "    \x1b[2mexpect(\x1b[22mlocator) failed", "    Locator:  locator('#a')", "    Expected: \x1b[32m0\x1b[39m", "    Received: 1", "    Call log:", "",
				"    Retry #1 ───", "    Error: again", "  2) " + other + " ", "    Error: flaky",
				"  1 failed", "    " + spec + " ", "  1 flaky", "    " + other + " ", "  7 passed (1.0m)", "  ✘  9 [signed-in] › tests/late.spec.ts:1:1 › cut off (4.0s)",
			},
			want: []model.Failure{{Test: spec, Error: "Error: the list, Locator: locator('#a'), Expected: 0, Received: 1"}},
		},
		"Playwright without a summary": {
			log:  []string{"  ✘  1 " + spec + " (4.0s)", "  ✘  3 " + other + " (2.0s)", "  ✓  4 " + other + " (retry #1) (2.0s)"},
			want: []model.Failure{{Test: spec}},
		},
		"Playwright without a named project": {
			log: []string{
				"  ✘  1 " + plain + " (4.0s)", "  ✘  2 " + plainToo + " (2.0s)", "  ✓  3 " + plainToo + " (retry #1) (2.0s)", "  1) " + plain + " ────", "", "    Error: the list", "    at tests/cart.spec.ts:12:3",
				"  1 failed", "    " + plain + " ────", "  1 flaky", "    " + plainToo + " ", "  7 passed (1.0m)",
			},
			want: []model.Failure{{Test: plain, Error: "Error: the list"}},
		},
		"without a named project, cut off": {
			log:  []string{"  ✘  1 " + plain + " (4.0s)", "  ✘  2 " + plainToo + " (2.0s)", "  ✓  3 " + plainToo + " (retry #1) (2.0s)"},
			want: []model.Failure{{Test: plain}},
		},
		"a slow Playwright test that passed on the second try, cut off": {
			log:  []string{"  ✘  1 " + spec + " (1.1m)", "  ✓  2 " + spec + " (retry #1) (2.0s)", "  ✘  3 " + other + " (1.0h)"},
			want: []model.Failure{{Test: other}},
		},
		"Go tests of a step that was cut off, and a step after it": {
			log: []string{
				"##[group]Run make test", "##[endgroup]", "--- FAIL: TestA (0.00s)", "    a_test.go:5: no",
				"##[group]Run make other", "##[endgroup]", "    a_test.go:9: of another step", "ok  \tacme.example/b\t0.1s",
				"##[group]Run ./report", "##[endgroup]", "--- FAIL: TestA (0.00s)",
			},
			want: []model.Failure{{Test: "TestA", Error: "a_test.go:5: no"}},
		},
		"two Playwright runs, the second cut off": {
			log:  []string{"Running 2 tests using 1 worker", "  ✓  1 " + spec + " (4.0s)", "  2 passed (1.0m)", "Running 2 tests using 1 worker", "  ✘  1 " + spec + " (4.0s)"},
			want: []model.Failure{{Test: spec}},
		},
		"two Playwright runs, the first cut off": {
			log:  []string{"Running 2 tests using 1 worker", "  ✘  1 " + spec + " (4.0s)", "Running 2 tests using 2 workers", "  ✓  1 " + spec + " (4.0s)", "  ✘  2 " + other + " (4.0s)", "  1) " + other + " ───", "    Error: no", "  1 failed", "    " + other + " ───", "  1 passed (1.0m)"},
			want: []model.Failure{{Test: spec}, {Test: other, Error: "Error: no"}},
		},
		"Playwright in two steps, and a report that repeats the first": {
			log: []string{
				"  1) " + spec + " ───", "    Error: no", "  1 failed", "    " + spec, "##[group]Run ./again", "##[endgroup]", "  ✘  1 " + other + " (4.0s)",
				"##[group]Run ./report", "##[endgroup]", "  1 failed", "    " + spec,
			},
			want: []model.Failure{{Test: spec, Error: "Error: no"}, {Test: other}},
		},
		"Playwright in three runs, which tell more and more of a test": {
			log: []string{
				"  ✘  1 " + spec + " (4.0s)", "  ✘  2 " + other + " (4.0s)", "Running 1 test using 1 worker", "  1) " + spec, "    Error: a", "  1 failed", "    " + spec,
				"Running 1 test using 1 worker", "  1) " + spec, "    Error: b", "  1 failed", "    " + spec,
			},
			want: []model.Failure{{Test: spec, Error: "Error: a"}, {Test: other}, {Test: spec, Error: "Error: b"}},
		},
		"Playwright out of time":            {log: []string{"Timed out waiting 600s for the test suite to run", "  7 passed (10.0m)"}, want: []model.Failure{{Test: "the whole suite", Error: "Timed out waiting 600s for the test suite to run"}}},
		"another failure of the job":        {log: []string{"##[error]No space left", "##[error]Process completed with exit code 1."}, want: []model.Failure{{Test: "the job", Error: "No space left"}}},
		"the script of a step is no output": {log: []string{"##[group]Run ./check", "--- FAIL: TestNo (0.00s)", "FAIL\tacme.example/a\t0.1s", "##[endgroup]"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(stamped(c.log...)))
			require.NoError(t, err)
			assert.Equal(t, &Result{Failures: c.want}, got)
		})
	}
}

func TestParse_KeepsLittle(t *testing.T) {
	lines := make([]string, 0, 2*(MaxFailures+3)+1)
	for i := range MaxFailures + 3 {
		lines = append(lines, fmt.Sprintf("--- FAIL: Test%d (0.00s)", i), "    a_test.go:5: "+strings.Repeat("é", maxLine))
	}
	got, err := Parse(strings.NewReader(stamped(append(lines, "FAIL\tacme.example/a\t0.1s")...)))
	require.NoError(t, err)
	assert.Len(t, got.Failures, MaxFailures)
	assert.Equal(t, 3, got.More)
	assert.Len(t, []rune(got.Failures[0].Error), maxError)

	_, err = Parse(io.MultiReader(strings.NewReader("a"), iotest.ErrReader(errors.New("cut"))))
	require.ErrorContains(t, err, "cut")
}

// manyCrosses is a log of runs without a summary, in which n tests failed once in each half.
func manyCrosses(n, runs int) string {
	var b strings.Builder
	for i := range 2 * n {
		if i%(2*n/runs) == 0 {
			b.WriteString("Running 9 tests using 2 workers\n")
		}
		fmt.Fprintf(&b, "  ✘  %d tests/cart.spec.ts:%d:5 › a test (4.0s)\n", i, i%n)
	}
	return b.String()
}

func TestParse_ManyFailuresOfManyRuns(t *testing.T) {
	const n = 5000
	got, err := Parse(strings.NewReader(manyCrosses(n, 100)))
	require.NoError(t, err)
	assert.Len(t, got.Failures, MaxFailures)
	assert.Equal(t, model.Failure{Test: "tests/cart.spec.ts:0:5 › a test"}, got.Failures[0])
	assert.Equal(t, n-MaxFailures, got.More)

	var p playwright
	for l := range strings.Lines(manyCrosses(n, 100)) {
		p.line(strings.TrimSuffix(l, "\n"))
	}
	assert.Len(t, p.failures(), n, "the second half repeats the first")
}

// The time for each line stays the same however many failures and runs there are.
func BenchmarkParse_DistinctFailures(b *testing.B) {
	for _, n := range []int{1000, 10_000, 100_000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			log := manyCrosses(n, n/10)
			b.SetBytes(int64(len(log)))
			for b.Loop() {
				if _, err := Parse(strings.NewReader(log)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestParse_TheStepThatBrokeBeforeTheTests(t *testing.T) {
	found, err := Parse(strings.NewReader("2026-12-01T11:59:00.1234567Z The run ended before the tests, at this step: seed (seed.log).\n"))

	require.NoError(t, err)
	assert.Equal(t, "seed (seed.log)", found.Step)
}
