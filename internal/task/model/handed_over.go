package model

import "time"

// HandedToReview is when somebody moved the task to the review it is in, zero when it is not
// in review or iamhero kept it there by itself.
func (t *Task) HandedToReview() (at time.Time) {
	n := len(t.StatusHistory)
	if t.Status != StatusReview || n == 0 {
		return at
	}
	if c := &t.StatusHistory[n-1]; c.To == StatusReview && !c.Auto {
		return c.ChangedAt
	}
	return at
}
