package gtd

import (
	"iter"
	"time"

	projectmodel "iamhero.dev/internal/project/model"
)

// NextBoundary is the earliest moment after the index's "now" at which a
// count can change without any write: the next UTC midnight (today, overdue
// of date-only due dates), a defer ending, a due time passing, a project
// coming due for review. The hub schedules a counts push for it instead of
// the browser polling. It is never zero: midnight always exists.
func (idx *Index) NextBoundary() time.Time {
	next := midnight(idx.now).AddDate(0, 0, 1)
	for at := range idx.boundaries() {
		if at.After(idx.now) && at.Before(next) {
			next = at
		}
	}
	return next
}

// LastBoundary is the latest such moment that has come: a list read before it
// may show other rows than one read now. At the earliest it is the last midnight.
func (idx *Index) LastBoundary() time.Time {
	last := midnight(idx.now)
	for at := range idx.boundaries() {
		if !at.After(idx.now) && at.After(last) {
			last = at
		}
	}
	return last
}

func midnight(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// boundaries are the moments of the open tasks and the projects at which a count
// changes, past ones too; the midnights are not among them.
func (idx *Index) boundaries() iter.Seq[time.Time] {
	return func(yield func(time.Time) bool) {
		for _, t := range idx.byID {
			if !active(t) {
				continue
			}
			if t.DeferUntil != nil && !yield(*t.DeferUntil) {
				return
			}
			// IsOverdue turns true just after the due instant, or after the
			// last second of a date-only day (which the midnight covers).
			if t.DueAt != nil && !yield(t.DueAt.Add(time.Second)) {
				return
			}
			if t.HeldBy != nil && t.HeldBy.Until != nil && !yield(*t.HeldBy.Until) {
				return
			}
		}
		for _, p := range idx.projects {
			if !yield(reviewDueAt(p)) {
				return
			}
		}
	}
}

// reviewDueAt is when ReviewDue turns true for the project.
func reviewDueAt(p *projectmodel.Project) time.Time {
	every := p.ReviewEveryDays
	if every <= 0 {
		every = projectmodel.DefaultReviewEveryDays
	}
	last := p.CreatedAt
	if p.LastReviewedAt != nil {
		last = *p.LastReviewedAt
	}
	return last.AddDate(0, 0, every)
}
