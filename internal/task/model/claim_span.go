package model

import (
	"slices"
	"time"

	"iamhero.dev/pkg/actor"
)

// ClaimSpan is a claim that was released: its holder had the task From To.
type ClaimSpan struct {
	ActorID  string
	From, To time.Time
	// Codex: the id or the name of the holder says so.
	Codex bool
	// Own: the holder released it itself before it ran out, so it still worked at To.
	Own bool
}

// ClaimSpans pairs the claims in ClaimLog with their releases, oldest first. A claim
// whose end is not certain is left out: it ran out, goes on, or an event was not stored.
func (t *Task) ClaimSpans() []ClaimSpan {
	log := slices.Clone(t.ClaimLog)
	// An event is stored after what it tells, so one can come late.
	slices.SortStableFunc(log, func(a, b ClaimEvent) int { return a.At.Compare(b.At) }) //nolint:gocritic // at most MaxClaimLog
	var out []ClaimSpan
	var open *ClaimEvent
	for i := range log {
		e := &log[i]
		if e.Action != ClaimActionReleased {
			open = e
			continue
		}
		if open != nil && actor.Holds(e.HolderID, open.ByID) && !t.claimedBetween(open.At, e.At) {
			out = append(out, ClaimSpan{ActorID: open.ByID, From: open.At, To: e.At, Codex: ByCodex(open.ByID, open.ByName), Own: !e.Lapsed && e.ReleasedOwn()})
		}
		open = nil
	}
	return out
}

// claimedBetween: ClaimStarts, which is never cut, has a claim that the log may lack.
func (t *Task) claimedBetween(from, to time.Time) bool {
	return slices.ContainsFunc(t.ClaimStarts, func(c ClaimStart) bool { //nolint:gocritic // a few
		return c.At.After(from) && c.At.Before(to)
	})
}
