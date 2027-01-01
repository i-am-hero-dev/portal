package reaction

import (
	"time"

	"iamhero.dev/internal/tasktier"
)

// Accepted is what says ok to a commit, whoever asked for it.
type Accepted struct {
	// At is the time of the newest ok that counts for the merge.
	At time.Time
	// CodexAt is the time of the newest ok of a Codex session, also when another
	// model said ok after it. Zero: there is none.
	CodexAt time.Time
}

// answers reports whether the ok takes the place of the record: that one is over
// without an ok, and the ok came later. An earlier one does it too when nobody gave
// the verdict of a check: then nothing was said against the commit. A review that a
// tier asks of Codex is answered by Codex only. A review that still goes on is waited for.
func (o *Accepted) answers(r *Record) bool {
	if o == nil || r.State == StateRequested || r.State == StateOK {
		return false
	}
	if r.Review == tasktier.ReviewCodex && !r.AnyModel {
		return !o.CodexAt.IsZero() && o.CodexAt.After(r.ended())
	}
	return (r.State != StateBack && r.anyModel()) || o.At.After(r.ended())
}

// refused reports whether the review said back after the ok. That holds also when
// the review is advice: its comment, which holds the head, is written later.
func (o *Accepted) refused(r *Record) bool {
	return o != nil && r.State == StateBack && !o.At.After(r.ended())
}

func (r *Record) ended() time.Time {
	if r.EndedAt != nil {
		return *r.EndedAt
	}
	return r.UpdatedAt
}
