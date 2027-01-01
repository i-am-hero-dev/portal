package sessionrelay

import "time"

// close forgets a thread that is proved to be closed; note and dropClosed say how.
func (o *codexOpen) close(sid string) {
	k := o.known[sid]
	delete(o.known, sid)
	if k != nil {
		o.prove(sid, k.heldAt)
	}
}

// foundAt is the heldAt of a thread that the present look finds. A look without a
// time of the hub keeps the last one known, also that of an end which it disproves.
func (o *codexOpen) foundAt(sid string) time.Time {
	if !o.looksAt.IsZero() {
		return o.looksAt
	}
	if k := o.known[sid]; k != nil {
		return k.heldAt
	}
	return o.proved[sid]
}

func (o *codexOpen) prove(sid string, heldAt time.Time) {
	if o.proved == nil {
		o.proved = map[string]time.Time{}
	}
	o.proved[sid] = heldAt
}

// closedAt says for the ended threads that are proved to be closed up to when the
// claims under the id were theirs: the last look that found the thread. A later
// claim may be of a terminal that took the thread up again without the daemon;
// nothing tells the two apart, so it is left to its lease. A thread that is not in
// the answer is only not served any more (its folder, or the channel is off).
func (o *codexOpen) closedAt(sids []string) map[string]time.Time {
	out := map[string]time.Time{}
	for _, sid := range sids {
		if at := o.proved[sid]; !at.IsZero() && o.known[sid] == nil {
			out[sid] = at
		}
	}
	return out
}

// keptThread is a thread in the state file. AwaySince is when the daemon last
// listed it, zero when it was listed as the file was written.
type keptThread struct {
	CodexThread
	AwaySince time.Time
	// Ended: the hub did not take its SessionEnd yet. Proved: see codexOpen.proved.
	Ended, Proved bool
	HeldAt        time.Time // see openThread.heldAt
}

// sameAs: the file need not be written for the difference.
func (k keptThread) sameAs(next keptThread) bool {
	return k.Cwd == next.Cwd && k.Ended == next.Ended && k.Proved == next.Proved &&
		k.AwaySince.IsZero() == next.AwaySince.IsZero() && next.HeldAt.Sub(k.HeldAt) < time.Minute
}
