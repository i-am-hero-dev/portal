package forecast

import (
	"math"
	"sort"
	"time"
)

// windowSamples returns the readable samples of [start, now], oldest first.
func windowSamples(samples []Sample, start, now time.Time) []Sample {
	out := make([]Sample, 0, len(samples))
	for _, s := range samples {
		if readable(s, now) && !s.At.Before(start) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// coverage is the share of the window's whole elapsed hours that hold at least
// one sample. An hour with no sample is a gap in what we know; it is never
// counted as an hour of zero use, and it lowers the coverage.
func coverage(inWindow []Sample, start time.Time, age time.Duration) float64 {
	hours := int(age.Hours()) // whole elapsed hours; the caller made sure it is >= 6
	if hours == 0 {
		return 0
	}
	seen := make(map[int]bool, hours)
	for _, s := range inWindow {
		if h := int(s.At.Sub(start).Hours()); h < hours {
			seen[h] = true
		}
	}
	return float64(len(seen)) / float64(hours)
}

// usedAt is the weekly use at a moment: the closest sample within DayTolerance,
// or, when none is that close, a straight line between the samples on each side
// of the gap. interpolated says which. found is false when the moment is not
// bracketed (nothing earlier than it in the window, or nothing later).
func usedAt(inWindow []Sample, at time.Time) (used float64, interpolated, found bool) {
	var near *Sample
	var before, after *Sample
	for i := range inWindow {
		s := &inWindow[i]
		d := s.At.Sub(at)
		if math.Abs(float64(d)) <= float64(DayTolerance) {
			if near == nil || math.Abs(float64(d)) < math.Abs(float64(near.At.Sub(at))) {
				near = s
			}
		}
		if !s.At.After(at) {
			before = s // the list is sorted: the last one wins
		} else if after == nil {
			after = s
		}
	}
	if near != nil {
		return near.Used, false, true
	}
	if before == nil || after == nil {
		return 0, false, false
	}
	span := after.At.Sub(before.At).Seconds()
	frac := at.Sub(before.At).Seconds() / span
	return before.Used + (after.Used-before.Used)*frac, true, true
}
