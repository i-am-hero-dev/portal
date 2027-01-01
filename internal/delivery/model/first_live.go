package model

import "time"

// FirstLive is when work of the task first came to production, zero when production has
// none of it. It is the earliest release that the record still has: a rollback takes its
// releases out, and work that is deployed again after one is live since then. A commit
// that only names the task is the work of others.
func (d *Delivery) FirstLive() time.Time {
	var first time.Time
	if d == nil {
		return first
	}
	for i := range d.Commits {
		c := &d.Commits[i]
		if !c.OnDefault || c.Mention {
			continue
		}
		if at := d.released(c); !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	return first
}
