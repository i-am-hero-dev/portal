// Package runsays is what a run of the checks says of itself, between scripts/citell and the
// waiter. It imports next to nothing: citell has to build when most of the code does not.
package runsays

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/gitsha"
)

// What a run says of itself: scripts/citell writes these as annotations of its check run.
// Any step of the job can write one too, so what they say is text to show and nothing else.
const (
	// TestedTitle has the commit of the base branch and the merge commit that was tested.
	TestedTitle = "iamhero: tested"
	// FailedTitle has the first test that failed, and on the next line what it said.
	FailedTitle = "iamhero: first failure"
	// OthersTitle has how many others failed, and the first MaxOthers of them on a line each.
	OthersTitle = "iamhero: other failures"
	// MissingTitle has the kinds of the shared test servers that did not start in the run.
	MissingTitle = "iamhero: test servers that did not start"
)

// MaxOthers is how many failures are named beside the first one.
const MaxOthers = 10

// servers are the kinds that scripts/with-test-servers.sh starts. No other word counts.
var servers = []struct{ kind, name string }{{"mongo", "MongoDB"}, {"redis", "Redis"}}

const (
	maxFailed = 200
	maxError  = 300
)

// Annotation is one of a check run.
type Annotation struct {
	Title   string `json:"title"`
	Message string `json:"message"`
}

// Said is what a run said. A part that it did not say, or not in this form, is empty.
type Said struct {
	Base, Tested string // the commit of the base branch and the merge
	// Failed is the first thing that failed and Error what it said, each on one line.
	Failed, Error string
	// Others failed too, and More that are not named.
	Others []string
	More   int
	// Missing are the names of the shared servers that did not start, such as MongoDB.
	Missing []string
}

// Told reads what a run said.
func Told(all []Annotation) (s Said) {
	for _, a := range all {
		first, rest, _ := strings.Cut(a.Message, "\n")
		switch a.Title {
		case TestedTitle:
			if b, m, ok := strings.Cut(strings.TrimSpace(first), " "); ok && gitsha.Full(b) && gitsha.Full(m) {
				s.Base, s.Tested = b, m
			}
		case FailedTitle:
			s.Failed, s.Error = short(first, maxFailed), short(rest, maxError)
		case OthersTitle:
			s.Others, s.More = others(first, rest)
		case MissingTitle:
			s.Missing = nil
			for _, known := range servers {
				if slices.Contains(strings.Fields(a.Message), known.kind) {
					s.Missing = append(s.Missing, known.name)
				}
			}
		}
	}
	return s
}

// others reads the number of the other failures and their names.
func others(number, lines string) (names []string, more int) {
	n, err := strconv.Atoi(strings.TrimSpace(number))
	if err != nil || n < 1 {
		return nil, 0
	}
	for l := range strings.SplitSeq(lines, "\n") {
		if l = short(l, maxFailed); l != "" && len(names) < min(n, MaxOthers) {
			names = append(names, l)
		}
	}
	return names, n - len(names)
}

// short puts s on one line of at most n characters.
func short(s string, n int) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "?")), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
