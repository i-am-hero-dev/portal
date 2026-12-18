// Package claudelimits is what a runner tells the hub about how much of a
// Claude login's limits is used: the weekly and the 5-hour window, each with
// its reset time and the moment it was measured.
//
// The numbers come from the machine and are shown to the owner, so they are
// cleaned on arrival. A missing number is unknown, never 0%: an absent window
// or an unreadable source must not look like an idle login.
package claudelimits

import (
	"math"
	"time"

	"iamhero.dev/internal/claudelimits/forecast"
)

// Where a number came from.
const (
	SourceCache = "cache" // the usage Claude Code cached in the profile's .claude.json
)

// Why a profile has no numbers at all. Anything else is cleaned to
// ReasonUnavailable, so a runner cannot put free text on the page.
const (
	ReasonNone        = ""
	ReasonNoFolder    = "folder_missing"
	ReasonNotSignedIn = "not_signed_in"
	ReasonNotMeasured = "not_measured_yet" // signed in, but Claude Code has not fetched the usage yet
	ReasonUnavailable = "source_unavailable"
)

// Window is one limit window of a login. Used is nil when the window is
// unknown (the source did not give it), never 0.
type Window struct {
	Used     *float64   `bson:"used,omitempty"     json:"used,omitempty"`     // percent, 0..100
	ResetsAt *time.Time `bson:"resetsAt,omitempty" json:"resetsAt,omitempty"` // when the window ends
	At       time.Time  `bson:"at,omitempty"       json:"at,omitempty"`       // when this number was measured
}

// Known reports whether the window has a number.
func (w Window) Known() bool { return w.Used != nil }

// Limits is what one profile reports: both windows and where they came from,
// or the reason there is nothing.
type Limits struct {
	Weekly   Window `bson:"weekly"   json:"weekly"`
	FiveHour Window `bson:"fiveHour" json:"fiveHour"`
	Source   string `bson:"source,omitempty" json:"source,omitempty"`
	Reason   string `bson:"reason,omitempty" json:"reason,omitempty"`
}

// MeasuredAt is the newest time either window was measured; zero when
// neither was.
func (l *Limits) MeasuredAt() time.Time {
	if l == nil {
		return time.Time{}
	}
	if l.Weekly.At.After(l.FiveHour.At) {
		return l.Weekly.At
	}
	return l.FiveHour.At
}

// Empty reports whether there is nothing to store: no number and no reason.
func (l *Limits) Empty() bool {
	return l == nil || (!l.Weekly.Known() && !l.FiveHour.Known() && l.Reason == ReasonNone)
}

// StaleAt reports whether a window measured at `at` is too old to count as
// current at `now`: older than an hour, the same bound the forecast uses.
func StaleAt(at, now time.Time) bool { return at.IsZero() || now.Sub(at) > forecast.StaleAfter }

// Clean repairs a runner-supplied value: a number outside 0..100 (or NaN) is
// unknown, a time in the far future is clamped to now, a reset time outside a
// sane range is dropped, and the source and reason are held to the known
// words. A window with no number keeps no reset time or measured time either:
// they would describe nothing. It never returns nil for a non-nil input.
func (l *Limits) Clean(now time.Time) *Limits {
	if l == nil {
		return nil
	}
	out := &Limits{Weekly: l.Weekly.clean(now), FiveHour: l.FiveHour.clean(now)}
	if l.Source == SourceCache {
		out.Source = l.Source
	}
	switch l.Reason {
	case ReasonNone, ReasonNoFolder, ReasonNotSignedIn, ReasonNotMeasured, ReasonUnavailable:
		out.Reason = l.Reason
	default:
		out.Reason = ReasonUnavailable
	}
	if out.Weekly.Known() || out.FiveHour.Known() {
		out.Reason = ReasonNone // numbers win: a reason says why there are none
	} else if out.Reason == ReasonNone {
		out.Reason = ReasonUnavailable // nothing known and no reason given: still not a 0%
	}
	return out
}

func (w Window) clean(now time.Time) Window {
	if w.Used == nil || math.IsNaN(*w.Used) || *w.Used < 0 || *w.Used > 100 {
		return Window{}
	}
	used := *w.Used
	out := Window{Used: &used, At: w.At}
	if out.At.IsZero() || out.At.After(now.Add(5*time.Minute)) {
		out.At = now // a clock that ran ahead (or none): the hub's own time
	}
	if w.ResetsAt != nil && w.ResetsAt.After(now.Add(-time.Hour)) && w.ResetsAt.Before(now.Add(8*24*time.Hour)) {
		r := *w.ResetsAt
		out.ResetsAt = &r
	}
	return out
}
