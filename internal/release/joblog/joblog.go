// Package joblog finds in the log of a job of GitHub Actions what failed: Go tests,
// packages that do not build, and Playwright tests.
package joblog

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"iamhero.dev/internal/release/model"
)

// TheJob is the Test of an error that GitHub gave the job itself, not a test in it.
const TheJob = "the job"

// Limits of what is kept of a log.
const (
	MaxFailures = 40
	maxLine     = 8 << 10
	maxTest     = 200
	maxError    = 300
)

// Result is what failed; More counts the failures beyond the first MaxFailures.
type Result struct {
	Failures []model.Failure
	More     int
	// Step is where scripts/browser-tests.sh says the run ended before the tests.
	Step string
}

var (
	stamp = regexp.MustCompile(`^\x{FEFF}?\d{4}-\d\d-\d\dT[0-9:.]+Z ?`)
	// goMatched is a line of a Go tool that the runner marked: setup-go has it do so.
	goMatched = regexp.MustCompile(`^##\[error\].*\.go:\d+:`)
	// beforeTests is the line that the script of the browser tests writes.
	beforeTests = regexp.MustCompile(`^The run ended before the tests, at this step: (.+)\.$`)
	ansi      = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

const (
	groupStart = "##[group]Run "
	groupEnd   = "##[endgroup]"
	jobError   = "##[error]"
	exitCode   = "Process completed with exit code"
)

// Parse reads a log to its end.
func Parse(r io.Reader) (*Result, error) {
	l, err := read(r)
	if err != nil {
		return nil, err
	}
	all := append(plainly(l.tests.failures()), l.browser.failures()...)
	left := l.tests.leftOut()
	if len(all) == 0 {
		all, left = l.problems, left+l.others
	}
	out := limited(all)
	out.More += left
	out.Step = l.step
	return out, nil
}

// First is the failure of the Go tools that the log names first, whatever its kind; the
// zero one when it names none. Parse lists the failures by kind instead.
func First(r io.Reader) (model.Failure, error) {
	l, err := read(r)
	if err != nil {
		return model.Failure{}, err
	}
	first, ok := l.tests.first()
	if !ok {
		return model.Failure{}, nil
	}
	return limited([]model.Failure{first}).Failures[0], nil
}

// jobLog is a log that was read.
type jobLog struct {
	tests    goTests
	browser  playwright
	problems []model.Failure
	others   int // problems beyond maxKept
	step     string
}

func read(r io.Reader) (*jobLog, error) { return readTaking(r, goTests{}, func(*goTests) {}) }

// readTaking calls take after each line, which may take out what the Go tools said so far.
func readTaking(r io.Reader, start goTests, take func(*goTests)) (*jobLog, error) {
	var (
		log    = jobLog{tests: start}
		known  = map[string]bool{}
		script bool // inside the text of a step, which is not its output
	)
	tests, browser := &log.tests, &log.browser
	err := eachLine(r, func(l string) {
		defer take(tests)
		switch {
		case strings.HasPrefix(l, groupStart):
			script = true
			tests.next() // nothing goes on in another step
			browser.next()
		case script:
			script = l != groupEnd
		case goMatched.MatchString(l):
			tests.line(strings.TrimPrefix(l, jobError))
		case strings.HasPrefix(l, jobError):
			switch msg := strings.TrimPrefix(l, jobError); {
			case strings.HasPrefix(msg, exitCode), known[msg]:
			case len(log.problems) == maxKept:
				log.others++
			default:
				known[msg] = true
				log.problems = append(log.problems, model.Failure{Test: TheJob, Error: msg})
			}
		default:
			if m := beforeTests.FindStringSubmatch(l); m != nil {
				log.step = m[1]
			}
			tests.line(l)
			browser.line(l)
		}
	})
	if err != nil {
		return nil, err
	}
	return &log, nil
}

// eachLine calls f with each line, without its time and colours. Of a very long line
// only the start counts.
func eachLine(r io.Reader, f func(l string)) error {
	in := bufio.NewReaderSize(r, maxLine)
	for {
		raw, more, err := in.ReadLine()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read log: %w", err)
		}
		line := string(raw)
		for more && err == nil {
			_, more, err = in.ReadLine()
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read log: %w", err)
		}
		f(strings.TrimRight(ansi.ReplaceAllString(stamp.ReplaceAllString(line, ""), ""), " \r"))
	}
}

func limited(all []model.Failure) *Result {
	out := &Result{}
	seen := map[model.Failure]bool{}
	for _, f := range all {
		f = model.Failure{Test: short(f.Test, maxTest), Error: short(f.Error, maxError)}
		if seen[f] {
			continue
		}
		seen[f] = true
		if len(out.Failures) == MaxFailures {
			out.More++
			continue
		}
		out.Failures = append(out.Failures, f)
	}
	return out
}

// short puts s on one line of at most n characters.
func short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(strings.ToValidUTF8(s, "?")), " "))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}
