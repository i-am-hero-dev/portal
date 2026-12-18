// Package forecast estimates whether a Claude login's weekly limit will last
// until it resets. It is a pure function over a list of usage samples: no
// storage, no clock (the caller passes "now"), no I/O, so every rule can be
// pinned by a table test.
//
// The result is an estimate, never a guarantee: the UI that shows it says so.
// The weekly use a login reports is a cumulative percentage that only grows
// inside a window and starts again from near zero when the window resets, so
// differences between two samples are real use however long the gap between
// them is. A gap in the samples is therefore a gap in what we know, not an
// hour of zero use.
package forecast

import (
	"math"
	"time"
)

// Rules of the forecast. They are constants, not options: the owner fixed them
// (see the package comment), and a caller cannot loosen them by accident.
const (
	// Window is the length of the weekly limit window.
	Window = 7 * 24 * time.Hour
	// StaleAfter is how old a sample may be and still count as "now".
	StaleAfter = time.Hour
	// MinWindowAge is how long a window must have run before it is forecast.
	MinWindowAge = 6 * time.Hour
	// MinCoverage is the share of the window's elapsed hours that must hold at
	// least one sample.
	MinCoverage = 0.5
	// DayWindow is the look-back of the recent rate; DayTolerance is how far
	// from exactly 24 hours ago a sample may be to stand for it.
	DayWindow    = 24 * time.Hour
	DayTolerance = time.Hour
)

// Sample is one reading of a login's weekly use.
type Sample struct {
	At    time.Time // when it was read
	Used  float64   // weekly use so far, percent 0..100
	Reset time.Time // when the weekly window it belongs to ends
}

// Reason says why there is no forecast.
type Reason string

// The reasons a forecast is refused. Each is a normal state, not an error.
const (
	ReasonNone         Reason = ""
	ReasonNoFreshData  Reason = "no_fresh_sample"  // no sample from the last hour
	ReasonResetPassed  Reason = "reset_passed"     // the newest sample's window already ended
	ReasonWindowYoung  Reason = "window_too_young" // under 6 hours since the window started
	ReasonLowCoverage  Reason = "low_coverage"     // samples cover under half of those hours
	ReasonNoWindowData Reason = "no_window_data"   // no usable sample inside the window
)

// Result is the forecast of one login's weekly window.
type Result struct {
	// Enough is false when there is not enough data; Reason says why and the
	// other fields are zero.
	Enough bool
	Reason Reason

	Now      time.Time // the time the forecast was made for
	Used     float64   // u_now: the newest fresh sample, percent
	Reset    time.Time // the end of the window being forecast
	Rate     float64   // percent per hour used for the projection
	RateWeek float64   // use so far divided by hours since the window started
	// RateDay is the use of the last 24 hours per hour; valid only when HasDay.
	RateDay float64
	HasDay  bool
	// DayInterpolated is set when the reading 24 hours ago was not sampled
	// within the tolerance and was estimated linearly across the gap.
	DayInterpolated bool

	// Projected is the use at the reset, percent; it can exceed 100.
	Projected float64
	// RunsOut is when the limit is projected to be reached; nil when the use
	// is not growing or the limit would outlast the window.
	RunsOut *time.Time
}

// Warn reports whether the projection reaches the limit before the reset.
func (r *Result) Warn() bool { return r.Enough && r.Projected >= 100 }

// Compute forecasts the window of the newest fresh sample. Samples may come in
// any order; unreadable ones (outside 0..100, NaN, from the future) are
// ignored, and so is every sample from before the window started: a sample
// from before the reset never counts in the new window.
func Compute(samples []Sample, now time.Time) Result {
	fresh, ok := newestFresh(samples, now)
	if !ok {
		return refuse(now, ReasonNoFreshData)
	}
	reset := fresh.Reset
	if !reset.After(now) {
		return refuse(now, ReasonResetPassed)
	}
	start := reset.Add(-Window)
	age := now.Sub(start)
	if age < MinWindowAge {
		return refuse(now, ReasonWindowYoung)
	}
	inWindow := windowSamples(samples, start, now)
	// The newest sample itself must belong to the window it names; otherwise
	// its reset time and its place in time disagree and nothing can be trusted.
	if len(inWindow) == 0 || fresh.At.Before(start) {
		return refuse(now, ReasonNoWindowData)
	}
	if coverage(inWindow, start, age) < MinCoverage {
		return refuse(now, ReasonLowCoverage)
	}

	res := Result{Enough: true, Now: now, Used: fresh.Used, Reset: reset}
	res.RateWeek = fresh.Used / age.Hours()
	res.Rate = res.RateWeek
	if age >= DayWindow {
		if u24, interpolated, found := usedAt(inWindow, now.Add(-DayWindow)); found {
			// Use can only grow inside a window; a reading that went down is
			// noise, not negative use.
			res.RateDay = math.Max(fresh.Used-u24, 0) / DayWindow.Hours()
			res.HasDay, res.DayInterpolated = true, interpolated
			res.Rate = 0.5*res.RateDay + 0.5*res.RateWeek
		}
	}
	res.Projected = fresh.Used + res.Rate*reset.Sub(now).Hours()
	if res.Rate > 0 {
		hours := (100 - fresh.Used) / res.Rate
		out := now.Add(time.Duration(hours * float64(time.Hour)))
		if out.Before(reset) {
			res.RunsOut = &out
		}
	}
	return res
}

func refuse(now time.Time, why Reason) Result { return Result{Reason: why, Now: now} }

// readable reports whether a sample can be trusted at all.
func readable(s Sample, now time.Time) bool {
	return !math.IsNaN(s.Used) && s.Used >= 0 && s.Used <= 100 && !s.At.After(now)
}

// newestFresh is u_now: the newest readable sample not older than StaleAfter.
func newestFresh(samples []Sample, now time.Time) (Sample, bool) {
	var best Sample
	found := false
	for _, s := range samples {
		if !readable(s, now) || now.Sub(s.At) > StaleAfter {
			continue
		}
		if !found || s.At.After(best.At) {
			best, found = s, true
		}
	}
	return best, found
}
