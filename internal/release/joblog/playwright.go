package joblog

import (
	"regexp"
	"strings"

	"iamhero.dev/internal/release/model"
)

// titleForm is how a test is named: its project, when that has a name, its place and its title.
const titleForm = `(?:\[[^\]]+\] › |[^›\s][^›]*:\d+:\d+ › ).+`

var (
	pwStart  = regexp.MustCompile(`^Running \d+ tests? using \d+ workers?`)
	pwCount  = regexp.MustCompile(`^\s+\d+ (failed|flaky|interrupted|skipped|did not run|passed)( \(.*\))?$`)
	pwDetail = regexp.MustCompile(`^\s+\d+\) (` + titleForm + `)$`)
	pwListed = regexp.MustCompile(`^\s+(` + titleForm + `)$`)
	pwMark   = regexp.MustCompile(`^\s+([✘✓])\s+\d+ (` + titleForm + `?)( \(retry #\d+\))?( \([0-9.]+(?:ms|s|m|h)\))?$`)
	pwMore   = regexp.MustCompile(`^(Locator|Expected|Received)\b.*:`)
	pwSuite  = regexp.MustCompile(`^Timed out waiting \d+s for the .+ to run$`)
)

// playwright reads the output of the Playwright runs of a job, each by itself. The summary of a run says which tests failed.
// A cross does not: one that passed on the second try has it too, and so have those that
// were cut off when the time of the suite was over.
type playwright struct {
	found   distinct // of the runs that are over
	summary bool     // there was one
	list    bool     // the lines name tests that failed
	about   string   // the test whose error is being read
	failed  []string
	crossed []string
	passed  map[string]bool
	errors  map[string][]string
	suite   []model.Failure
}

func (p *playwright) line(l string) {
	if pwStart.MatchString(l) {
		p.next()
		return
	}
	if m := pwCount.FindStringSubmatch(l); m != nil {
		p.summary, p.list, p.about = true, m[1] == "failed", ""
		return
	}
	if m := pwDetail.FindStringSubmatch(l); m != nil {
		if p.errors == nil {
			p.errors = map[string][]string{}
		}
		p.about, p.list = strings.TrimRight(m[1], "─ "), false
		return
	}
	if m := pwMark.FindStringSubmatch(l); m != nil {
		p.mark(m[1] == "✓", m[2])
		return
	}
	if pwSuite.MatchString(l) {
		p.suite = append(p.suite, model.Failure{Test: "the whole suite", Error: l})
		return
	}
	if p.list {
		if m := pwListed.FindStringSubmatch(l); m != nil {
			p.failed = append(p.failed, strings.TrimRight(m[1], "─ "))
			return
		}
		p.list = false
	}
	p.detail(strings.TrimSpace(l))
}

func (p *playwright) mark(ok bool, test string) {
	if p.passed == nil {
		p.passed = map[string]bool{}
	}
	if ok {
		p.passed[test] = true
	} else {
		p.crossed = append(p.crossed, test)
	}
}

// detail keeps the first line of the error of a test, and what it expected.
func (p *playwright) detail(l string) {
	if p.about == "" || l == "" {
		return
	}
	if got := p.errors[p.about]; len(got) == 0 || pwMore.MatchString(l) && len(got) < 4 {
		p.errors[p.about] = append(got, l)
	}
}

// next ends the run that was read: what it said counts for no other one.
func (p *playwright) next() {
	p.failures()
	*p = playwright{found: p.found}
}

// failures are those of all runs. A test that two runs or a report name twice stands once
// for each of its errors.
func (p *playwright) failures() []model.Failure {
	for _, f := range p.ofRun() {
		p.found.add(f)
	}
	return p.found.all
}

func (p *playwright) ofRun() []model.Failure {
	names := p.failed
	if !p.summary {
		for _, t := range p.crossed {
			if !p.passed[t] {
				names = append(names, t)
			}
		}
	}
	var out []model.Failure
	seen := map[string]bool{} // before the error is joined: a long one would be copied for each repeat
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, model.Failure{Test: n, Error: strings.Join(p.errors[n], ", ")})
		}
	}
	return append(out, p.suite...)
}
