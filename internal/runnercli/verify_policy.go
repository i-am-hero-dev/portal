package runnercli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// stallLimit is how many verify results in a row without fewer errors end
// the run (HERO-285): a run whose errors keep falling goes on, one that
// stays put stops after two flat tries instead of spending its budget.
const stallLimit = 2

// nextTry decides after a red verify whether the agent gets another try.
// errs holds the error count of every verify so far (newest last); tries is
// how many agent attempts ran. why explains a stop for the run's reason.
func nextTry(errs []int, tries, maxTries int) (again bool, why string) {
	if tries >= maxTries {
		return false, fmt.Sprintf("verify still red after %d tries (limit)", tries)
	}
	flat := 0
	for i := len(errs) - 1; i > 0 && errs[i] >= errs[i-1]; i-- {
		flat++
	}
	if flat >= stallLimit {
		return false, fmt.Sprintf("verify stopped improving: errors %s", joinInts(errs))
	}
	return true, ""
}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, " → ")
}

var (
	// "--- FAIL: TestX" lines of go test.
	goTestFail = regexp.MustCompile(`(?m)^\s*--- FAIL: `)
	// "path/file.go:12:3: message": compile, vet and lint findings.
	goPosLine = regexp.MustCompile(`(?m)^\S+\.go:\d+(:\d+)?: `)
	// "12 issues:" summary of golangci-lint.
	lintIssues = regexp.MustCompile(`(?m)^(\d+) issues?\.?:?\s*$`)
)

// countErrors estimates how many problems one failed command reported, so
// the policy can tell progress from a stall. Known formats are counted;
// anything else counts as one. A passed command counts zero.
func countErrors(output string, exit int) int {
	if exit == 0 {
		return 0
	}
	if m := lintIssues.FindStringSubmatch(output); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n
		}
	}
	n := len(goTestFail.FindAllString(output, -1)) + len(goPosLine.FindAllString(output, -1))
	if n == 0 {
		return 1
	}
	return n
}
