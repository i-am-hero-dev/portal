package joblog

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

func TestParse_ATestThatFailedByItsSubtests(t *testing.T) {
	got, err := Parse(strings.NewReader(strings.Join([]string{
		"--- FAIL: TestA (0.00s)", "    --- FAIL: TestA/b (0.00s)", "        --- FAIL: TestA/b/c (0.00s)", "            a_test.go:5: no",
		"--- FAIL: TestA-1 (0.00s)", "--- FAIL: TestAB (0.00s)", "FAIL\tacme.example/a\t0.1s",
		"--- FAIL: TestA (0.00s)", "FAIL\tacme.example/b\t0.1s",
	}, "\n")))
	require.NoError(t, err)
	assert.Equal(t, []model.Failure{
		{Test: "TestA/b/c in acme.example/a", Error: "a_test.go:5: no"}, {Test: "TestA-1 in acme.example/a"}, {Test: "TestAB in acme.example/a"}, {Test: "TestA in acme.example/b"},
	}, got.Failures, "names that only begin alike and another package do not count")
}

// deepNames are failing tests, each some levels deep.
func deepNames(levels int) *goTests {
	g := &goTests{}
	for i := range maxKept {
		g.done = append(g.done, &goTest{name: fmt.Sprintf("TestA%04d", i) + strings.Repeat("/x", levels), pkg: "acme.example/a"})
	}
	return g
}

func TestFailures_NoStringForEachLevelOfAName(t *testing.T) {
	g := deepNames(400)
	allocs := testing.AllocsPerRun(1, func() { g.failures() })
	assert.Less(t, allocs, 5.0*maxKept, "a few for each name, however deep it is")
}

// The memory grows with the length of the names, not with its square.
func BenchmarkFailures_DeepNames(b *testing.B) {
	for _, levels := range []int{40, 400, 4000} {
		b.Run(fmt.Sprint(levels), func(b *testing.B) {
			g := deepNames(levels)
			b.ReportAllocs()
			for b.Loop() {
				if got := len(g.failures()); got != maxKept {
					b.Fatal(got)
				}
			}
		})
	}
}
