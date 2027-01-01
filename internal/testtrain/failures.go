package testtrain

import (
	"regexp"
	"slices"
	"strings"
)

// Failure is a failed test as the output names it, for people to read. Whether the
// tests passed is said by the exit code, never by these words.
type Failure struct {
	Name  string
	Lines []string // the first ones it printed
}

const (
	maxFailures = 10
	failLines   = 5
)

var (
	ansi     = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	goFail   = regexp.MustCompile(`^\s*--- FAIL: (\S+) \(`)
	goBuild  = regexp.MustCompile(`^FAIL\s+(\S+ \[(?:build|setup) failed\])`)
	goBreak  = regexp.MustCompile(`^\s*(=== |--- |FAIL\b|ok\s|PASS\b)`)
	pwBlock  = regexp.MustCompile(`^\s+\d+\) (\S.*\.[jt]sx?:\d+:\d+ .*?)[\s─]*$`)
	pwFailed = regexp.MustCompile(`^\s+\d+ failed\s*$`)
	pwName   = regexp.MustCompile(`^\s+(\S.*\.[jt]sx?:\d+:\d+ .*?)[\s─]*$`)
)

// failures finds the failed tests of Go and Playwright in the output, and how many more
// there are than it returns.
func failures(log string) (out []Failure, more int) {
	lines := strings.Split(ansi.ReplaceAllString(log, ""), "\n")
	for i, l := range lines {
		if m := goBuild.FindStringSubmatch(l); m != nil {
			out = append(out, Failure{Name: m[1]})
		}
		if m := goFail.FindStringSubmatch(l); m != nil {
			out = append(out, Failure{Name: m[1], Lines: first(lines[i+1:], goBreak)})
		}
	}
	// A test with a failed subtest failed because of it: only the subtest is named.
	out = slices.DeleteFunc(slices.Clone(out), func(f Failure) bool {
		return slices.ContainsFunc(out, func(o Failure) bool { return strings.HasPrefix(o.Name, f.Name+"/") })
	})
	out = append(out, browser(lines)...)
	seen := map[string]bool{}
	out = slices.DeleteFunc(out, func(f Failure) bool {
		had := seen[f.Name]
		seen[f.Name] = true
		return had
	})
	return out[:min(len(out), maxFailures)], max(0, len(out)-maxFailures)
}

// browser reads the output of Playwright: a numbered block per test, and at the end the
// names of those that failed. A test that passed on a retry has a block too, so the names
// at the end count when they are there.
func browser(lines []string) []Failure {
	var blocks, out []Failure
	summary := -1
	for i, l := range lines {
		if m := pwBlock.FindStringSubmatch(l); m != nil {
			blocks = append(blocks, Failure{Name: m[1], Lines: first(lines[i+1:], pwBlock)})
		}
		if pwFailed.MatchString(l) {
			summary = i
		}
	}
	if summary < 0 {
		return blocks
	}
	for _, l := range lines[summary+1:] {
		m := pwName.FindStringSubmatch(l)
		if m == nil {
			break
		}
		f := Failure{Name: m[1]}
		if i := slices.IndexFunc(blocks, func(b Failure) bool { return b.Name == f.Name }); i >= 0 {
			f.Lines = blocks[i].Lines
		}
		out = append(out, f)
	}
	return out
}

// first are the first lines with text, up to one that matches stop.
func first(lines []string, stop *regexp.Regexp) []string {
	var out []string
	for _, l := range lines {
		if len(out) == failLines || stop.MatchString(l) {
			break
		}
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
