package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// apart keeps two intervals from sharing an answer: Covers reaches back by the
// slack.
const apart = StartSlack + time.Millisecond

// PaidOnce gives every answer of a session to one task. ivs are all intervals of
// the sessions they name. A review often starts to count while its session still
// reads another task, so its time is cut: a claim goes before a review, and of
// two reviews the one that ended first. A review with no time of its own is left
// out. Of two claims that share a moment, see switched.
//
// This is worked out on every read and never stored, so nothing that writes an
// interval, or fails half way, can have an answer paid for twice.
func PaidOnce(ivs []Interval) []Interval {
	bySession := map[string][]*Interval{}
	for i := range ivs {
		bySession[ivs[i].SessionID] = append(bySession[ivs[i].SessionID], &ivs[i])
	}
	near := neighbours(bySession)
	out := make([]Interval, 0, len(ivs))
	for i := range ivs {
		iv := ivs[i]
		if !iv.Review {
			switched(&iv, near)
		} else {
			from, to := ownTime(&iv, bySession[iv.SessionID])
			if from.After(to) {
				continue
			}
			iv.From, iv.To = from, &to
		}
		out = append(out, iv)
	}
	return out
}

// switched cuts the claim iv where it shares answers with another claim of its session.
// The later claim has them, also the one that called it, so it reaches back by the slack,
// but not into what called the earlier claim.
func switched(iv *Interval, near map[bson.ObjectID][]*Interval) {
	lowest := reach(iv, near[iv.ID])
	to := iv.To
	for _, o := range near[iv.ID] {
		if !overtakes(iv, o) {
			continue
		}
		// Not over iv.To: then iv keeps all it covers.
		if cut := reach(o, near[o.ID]); !cut.After(*iv.To) {
			if end := cut.Add(-time.Millisecond); end.Before(*to) {
				to = &end
			}
		}
	}
	if lowest.After(iv.Start()) {
		iv.From = lowest.Add(StartSlack)
	}
	iv.To = to
}

// reach is the first moment that the claim iv is paid from.
func reach(iv *Interval, session []*Interval) time.Time {
	lowest := iv.Start()
	for _, o := range session {
		if !overtakes(o, iv) {
			continue
		}
		// The call of o stays with o. One that a release reopened had no call, and it may
		// end before its From (see StartAfter).
		floor := o.From
		if o.To.Before(o.From) {
			floor = o.Start()
		}
		if floor.After(lowest) {
			lowest = floor
		}
	}
	return lowest
}

// overtakes reports whether next is a later claim that shares answers with prev.
func overtakes(prev, next *Interval) bool {
	if prev.Review || next.Review || prev.ID == next.ID || prev.To == nil {
		return false
	}
	before, after := begin(prev), begin(next)
	later := after.After(before) || after.Equal(before) && next.ID.Hex() > prev.ID.Hex()
	return later && !next.Start().After(*prev.To) && (next.To == nil || !next.To.Before(*prev.To))
}

// begin orders the claims: From, or To when a claim ended before it.
func begin(iv *Interval) time.Time {
	if iv.To != nil && iv.To.Before(iv.From) {
		return *iv.To
	}
	return iv.From
}

// ownTime is the part of the review r that no other interval of its session
// pays for.
func ownTime(r *Interval, session []*Interval) (from, to time.Time) {
	from, to = r.From, *r.To
	for _, o := range session {
		if o.ID == r.ID {
			continue
		}
		if o.To != nil && endsFirst(o, r) {
			if end := o.To.Add(apart); end.After(from) {
				from = end
			}
			continue
		}
		if start := o.From.Add(-apart); !o.Review && start.Before(to) {
			to = start
		}
	}
	return from, to
}

// endsFirst: o ended before the review r. At the same moment a claim goes first,
// then the smaller id.
func endsFirst(o, r *Interval) bool {
	if o.To.Equal(*r.To) {
		return !o.Review || o.ID.Hex() < r.ID.Hex()
	}
	return o.To.Before(*r.To)
}
