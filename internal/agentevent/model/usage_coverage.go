package model

import "time"

// usageCut reports whether older answers may be missing from an upload:
// the hub cut some, the hook says it dropped some, or a hook too old to say
// sent a full cap's worth (it cut at the same MaxUsage silently).
func usageCut(hookDropped *int, sent, hubCut int) bool {
	if hubCut > 0 {
		return true
	}
	if hookDropped == nil {
		return sent >= MaxUsage
	}
	return *hookDropped > 0
}

// uncovered reports whether any of the task's intervals reaches time the
// session's usage does not cover: before From (older answers were cut) or
// between Through and LastAt (later turns came from an upload without
// usage).
func (s *SessionUsage) uncovered(ivs []Interval) bool {
	// Stored before coverage was recorded: nothing says the usage is
	// complete (an old hook may have moved the turns on since), so any
	// interval counts as not covered until a new hook uploads again.
	if s.Through == nil {
		return len(ivs) > 0
	}
	for i := range ivs {
		iv := &ivs[i]
		if s.From != nil && iv.Start().Before(*s.From) {
			return true
		}
		if s.Through.Before(s.LastAt) && overlaps(iv, *s.Through, s.LastAt) {
			return true
		}
	}
	return false
}

// overlaps reports whether the interval shares any time with (after, until].
func overlaps(iv *Interval, after, until time.Time) bool {
	if iv.To != nil && !iv.To.After(after) {
		return false
	}
	return !iv.Start().After(until)
}

// endsBefore reports whether the known usage ends before every interval begins.
func (s *SessionUsage) endsBefore(ivs []Interval) bool {
	if s.Through == nil {
		return false
	}
	for i := range ivs {
		if !s.Through.Before(ivs[i].Start()) {
			return false
		}
	}
	return true
}
