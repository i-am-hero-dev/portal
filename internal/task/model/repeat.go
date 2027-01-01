// Package model — repeat.go defines repeating tasks.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// Repeat units.
const (
	RepeatDay   = "day"
	RepeatWeek  = "week"
	RepeatMonth = "month"
	RepeatYear  = "year"
)

// Repeat anchors (OmniFocus): "due" keeps a fixed schedule (pay rent on the
// 1st), "completion" restarts the interval when the task is done (water the
// plants a week after you last did).
const (
	RepeatFromDue        = "due"
	RepeatFromCompletion = "completion"
)

// RepeatRule makes a task recur: when it is completed, the next occurrence
// is created with its dates moved by Every × Unit.
type RepeatRule struct {
	Every int    `bson:"every" json:"every"`
	Unit  string `bson:"unit"  json:"unit"`
	From  string `bson:"from"  json:"from"`
}

// Validate checks the rule.
func (r *RepeatRule) Validate() error {
	if r.Every < 1 || r.Every > 365 {
		return errx.Validation("repeat every must be between 1 and 365")
	}
	switch r.Unit {
	case RepeatDay, RepeatWeek, RepeatMonth, RepeatYear:
	default:
		return errx.Validation("repeat unit must be day, week, month or year")
	}
	if r.From == "" {
		r.From = RepeatFromDue
	}
	if r.From != RepeatFromDue && r.From != RepeatFromCompletion {
		return errx.Validation("repeat from must be due or completion")
	}
	return nil
}

// add moves t forward by one interval.
func (r *RepeatRule) add(t time.Time) time.Time {
	switch r.Unit {
	case RepeatDay:
		return t.AddDate(0, 0, r.Every)
	case RepeatWeek:
		return t.AddDate(0, 0, 7*r.Every)
	case RepeatMonth:
		return t.AddDate(0, r.Every, 0)
	}
	return t.AddDate(r.Every, 0, 0)
}

// NextDates computes defer/due of the next occurrence of t completed at
// completedAt. The anchor is the due date (From=due, when there is one) or
// the completion time; the defer date keeps its distance to the due date.
// Without one, a repeat that counts from completion, or has no date at all, is
// deferred for the interval: it would be offered again at once.
func (r *RepeatRule) NextDates(t *Task, completedAt time.Time) (deferUntil, due *time.Time) {
	anchor := completedAt
	if r.From == RepeatFromDue && t.DueAt != nil {
		anchor = *t.DueAt
	}
	next := r.add(anchor)
	switch {
	case t.DueAt != nil:
		due = &next
		if t.DeferUntil != nil {
			d := next.Add(t.DeferUntil.Sub(*t.DueAt))
			deferUntil = &d
		} else if r.From == RepeatFromCompletion {
			deferUntil = &next
		}
	case t.DeferUntil != nil:
		base := completedAt
		if r.From == RepeatFromDue {
			base = *t.DeferUntil
		}
		d := r.add(base)
		deferUntil = &d
	default:
		deferUntil = &next
	}
	return deferUntil, due

}

// RepeatState is stored on a repeating task.
type RepeatState struct {
	Rule RepeatRule `bson:"rule" json:"rule"`
	// NextID is the occurrence created when this one was completed; set once,
	// so re-opening and re-completing a task never creates a second copy.
	NextID *bson.ObjectID `bson:"nextID,omitempty" json:"nextID,omitempty"`
}
