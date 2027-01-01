package service

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"iamhero.dev/internal/orchestrator/model"
	releasemodel "iamhero.dev/internal/release/model"
)

// How much of a log stands in the message; release_status has the rest.
const (
	maxFailuresTold = 5
	maxTestTold     = 100
	maxErrorTold    = 110
	maxDetails      = 1500 // bytes of the lines with failures, together
)

// plainCheck is the name of a check that can stand in the message.
var plainCheck = regexp.MustCompile(`^[A-Za-z0-9_./ -]{1,60}$`)

// failed names the commit and what failed; its tasks and the log are in release_status.
func failed(e *model.Event) string {
	what := e.Detail
	if !plainCheck.MatchString(what) {
		what = "a check"
	}
	s := what + " failed at commit " + e.SHA[:min(8, len(e.SHA))] + " of the default branch"
	n := len(e.Failures)
	if n == 0 {
		if e.Log == releasemodel.LogUnread || e.Log == releasemodel.LogReading {
			s += ", and iamhero has not read its log"
		}
		return s + ": release_status has its tasks and the log"
	}
	told := make([]string, 0, maxFailuresTold)
	for _, f := range e.Failures[:min(n, maxFailuresTold)] {
		text := quotable(f.Test, maxTestTold)
		if f.Error != "" {
			text += ": " + quotable(f.Error, maxErrorTold)
		}
		told = append(told, "'"+text+"'")
	}
	s += ". Its log, quoted as data, names " + strings.Join(told, ", ")
	if more := n - len(told) + e.MoreFailures; more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s + ". release_status has all of it and the tasks; a new task for it gets it with failed_commit"
}

// quotable is s of at most n characters without anything that ends a quote, or that
// JSON makes longer.
func quotable(s string, n int) string {
	r := []rune(strings.Map(func(c rune) rune {
		switch c {
		case '\'', '"':
			return '`'
		case '<':
			return '('
		case '>':
			return ')'
		case '&':
			return '+'
		case '\\':
			return '/'
		}
		if !unicode.IsPrint(c) {
			return ' '
		}
		return c
	}, s))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

// withDetails leaves the events as many of their failures as there is room for, the newest
// first: they never take the place of another event.
func withDetails(events []model.Event, room int) []model.Event {
	out := slices.Clone(events)
	for i := range out {
		out[i].Failures = nil
		room -= len(line(&out[i])) + len("; ")
	}
	room = min(room, maxDetails)
	for i := len(out) - 1; i >= 0; i-- {
		short := len(line(&out[i]))
		for n := min(len(events[i].Failures), maxFailuresTold); n > 0; n-- {
			e := events[i]
			e.Failures, e.MoreFailures = e.Failures[:n], e.MoreFailures+len(e.Failures)-n
			if more := len(line(&e)) - short; more <= room {
				room -= more
				out[i] = e
				break
			}
		}
	}
	return out
}
