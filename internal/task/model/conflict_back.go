package model

import (
	"slices"
	"time"
)

// ConflictBack is when a task was sent back for a conflict of a pull request without an ok,
// or one the owner was asked to merge, with no hand-over since. It counts as a back.
func (t *Task) ConflictBack() (at time.Time, ok bool) {
	if t.WorkStatus() == StatusReview {
		return time.Time{}, false
	}
	for _, c := range slices.Backward(t.StatusHistory) {
		switch {
		case c.To == StatusReview:
			return time.Time{}, false
		case c.ConflictBack:
			return c.ChangedAt, true
		}
	}
	return time.Time{}, false
}
