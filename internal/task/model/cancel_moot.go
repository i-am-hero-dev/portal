package model

import "time"

// CancelMoot are the ids of the open questions that the cancel of the task made moot:
// those that were there when it was cancelled last, the split offer too. One with commits
// stays, they hold the release all the same. One that is being sorted cannot be answered
// yet. None when the task is not cancelled now or its history has no cancel.
func (t *Task) CancelMoot() []string {
	if t.Status != StatusCancelled {
		return nil
	}
	var cancel *StatusChange
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; c.To == StatusCancelled && c.From != StatusCancelled { // a snooze is an entry too, no move
			cancel = c
		}
	}
	if cancel == nil {
		return nil
	}
	var ids []string
	for i := range t.Questions {
		q := &t.Questions[i]
		if q.Open() && !q.InTriage() && len(q.Commits) == 0 && cancel.foundAsked(i, q) {
			ids = append(ids, q.ID)
		}
	}
	return ids
}

// foundAsked reports whether the question at index i was there when the status changed.
// Questions are only ever added at the end, so their number tells. A change from before it
// was counted has only its time, in milliseconds: of the same one the question stays open.
func (c *StatusChange) foundAsked(i int, q *Question) bool {
	if c.Questions != nil {
		return i < *c.Questions
	}
	return q.AskedAt.Truncate(time.Millisecond).Before(c.ChangedAt.Truncate(time.Millisecond))
}
