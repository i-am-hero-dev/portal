// Package model — gtd.go holds the GTD project attributes.
package model

import "time"

// Project types (OmniFocus): in a sequential project only the first open
// task is available; a single-action list is a bag of unrelated tasks.
const (
	TypeParallel     = "parallel"
	TypeSequential   = "sequential"
	TypeSingleAction = "single_action"
)

// Project statuses. on_hold is GTD "someday/maybe": its tasks are not
// available until the project is active again.
const (
	StatusActive  = "active"
	StatusOnHold  = "on_hold"
	StatusDropped = "dropped"
	StatusDone    = "done"
)

// DefaultReviewEveryDays is the weekly review cadence.
const DefaultReviewEveryDays = 7

// IsValidType reports whether t is a known project type.
func IsValidType(t string) bool {
	return t == TypeParallel || t == TypeSequential || t == TypeSingleAction
}

// IsValidStatus reports whether s is a known project status.
func IsValidStatus(s string) bool {
	return s == StatusActive || s == StatusOnHold || s == StatusDropped || s == StatusDone
}

// EffectiveType returns the type, treating empty (old documents) as parallel.
func (p *Project) EffectiveType() string {
	if p.Type == "" {
		return TypeParallel
	}
	return p.Type
}

// EffectiveStatus returns the status, treating empty (old documents) as active.
func (p *Project) EffectiveStatus() string {
	if p.Status == "" {
		return StatusActive
	}
	return p.Status
}

// ReviewDue reports whether the project is due for review at now: active or
// on-hold projects whose last review is older than their interval.
func (p *Project) ReviewDue(now time.Time) bool {
	st := p.EffectiveStatus()
	if st != StatusActive && st != StatusOnHold {
		return false
	}
	every := p.ReviewEveryDays
	if every <= 0 {
		every = DefaultReviewEveryDays
	}
	last := p.CreatedAt
	if p.LastReviewedAt != nil {
		last = *p.LastReviewedAt
	}
	return !now.Before(last.AddDate(0, 0, every))
}
