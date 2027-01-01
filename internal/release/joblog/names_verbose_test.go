package joblog

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// With -v the error of a test stands before its result: more started tests than a release
// keeps must not take it away.
func TestNames_AStartedTestBeyondTheLimitKeepsItsError(t *testing.T) {
	const pkg, step = "FAIL\tacme.example/a\t0.1s\n", "##[group]Run make other\n##[endgroup]\n"
	started := repeated(maxKept, "=== RUN   Test%d")
	late := repeated(maxKept, "--- PASS: Test%d (0.1s)")
	a := func(why string) string {
		return "=== RUN   TestA\n    a_test.go:1: " + why + "\n--- FAIL: TestA (0.1s)\n"
	}
	for name, c := range map[string]struct {
		log  string
		want []string
	}{
		"a failed subtest": {started + a("no") + "    --- FAIL: TestA/x (0.1s)\n" + late + pkg,
			[]string{"TestA in acme.example/a", "TestA/x in acme.example/a"}},
		"a cut step and another error": {started + a("no") + step + started + a("other") + late + pkg,
			[]string{"TestA", "TestA in acme.example/a"}},
		"a panic that names its test": {started + a("no") + "panic: late\nrunning tests:\n\t\tTestSlow (1s)\n" + late + pkg,
			[]string{"TestA in acme.example/a", "TestSlow in acme.example/a"}},
	} {
		assert.Equal(t, c.want, namesOf(t, c.log), name)
	}
}
