// Package model provides task domain data structures.
package model

import (
	"time"

	"iamhero.dev/pkg/actor"
)

// Reasons of the moves that a parent makes because of its subtasks: the work, and what was
// opened again, is theirs.
const (
	ReasonAutoComplete = "auto-complete"
	ReasonAutoRevert   = "auto-revert"
)

// OfSubtasks: the system moved the task because of its subtasks.
func (c *StatusChange) OfSubtasks() bool {
	return c.ActorType == string(actor.TypeSystem) && (c.Reason == ReasonAutoComplete || c.Reason == ReasonAutoRevert)
}

// StatusChange records a single status transition for audit trail purposes.
// Embedded in the Task document's statusHistory array for atomic reads —
// no separate collection query needed for task-level display.
type StatusChange struct {
	From string `bson:"from" json:"from"`
	To   string `bson:"to" json:"to"`
	// ChangedBy is the actor ID: user ID, token ID or "system". Entries
	// written before ActorType existed hold the tenant ID for everyone.
	ChangedBy string `bson:"changedBy" json:"changedBy"`
	// ActorType is user, agent or system; ActorName is the display name
	// (token name for agents). Empty on entries written before HERO-66.
	ActorType string    `bson:"actorType,omitempty" json:"actorType,omitempty"`
	ActorName string    `bson:"actorName,omitempty" json:"actorName,omitempty"`
	ChangedAt time.Time `bson:"changedAt" json:"changedAt"`
	// Reason is set for system-initiated changes (e.g., "auto-complete", "auto-revert").
	// Empty for user-initiated status changes.
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
	// Auto marks a step the system took on the way of a direct close by the
	// owner (HERO-249): todo → in_progress → review → done in one go. The
	// entries exist so transition listeners (webhooks, delivery, reports)
	// see a normal path; Reason holds the owner's explanation. It also marks a
	// return to review that is no hand-over (task.ReviewRestorer).
	Auto bool `bson:"auto,omitempty" json:"auto,omitempty"`
	// SentBackAt is the commit whose review, a back, made this move. Empty for every
	// other move, also one that the same reviewer made by hand.
	SentBackAt string `bson:"sentBackAt,omitempty" json:"sentBackAt,omitempty"`
	// MovedFor is the key of the auto-merge verdict that made this move. A look that goes on
	// after a failure knows by it that the move for its verdict was made.
	MovedFor string `bson:"movedFor,omitempty" json:"movedFor,omitempty"`
	// ConflictBack marks a move for a conflict that counts as a back, see Task.ConflictBack.
	ConflictBack bool `bson:"conflictBack,omitempty" json:"conflictBack,omitempty"`
	// Questions is how many questions the task had when it was cancelled; nil for every
	// other move, and for a cancel from before they were counted (Task.CancelMoot).
	Questions *int `bson:"questions,omitempty" json:"-"`
}

// By names who made the change for timelines (actor.DisplayName). A change
// whose ChangedBy is "system" is a system step whatever type it recorded.
func (c StatusChange) By() string { //nolint:gocritic // 128 bytes since the Auto flag; a value receiver keeps StatusChange{}.By() callable
	t := actor.Type(c.ActorType)
	if c.ChangedBy == "system" {
		t = actor.TypeSystem
	}
	return actor.DisplayName(t, c.ActorName, c.ChangedBy)
}

// ClosedSince is when the task was closed, zero for an open one and for one whose
// history does not tell.
func (t *Task) ClosedSince() time.Time {
	if !IsClosed(t.Status) || len(t.StatusHistory) == 0 {
		return time.Time{}
	}
	return t.StatusHistory[len(t.StatusHistory)-1].ChangedAt
}

// Round counts the moves of the task. Its history is only added to, so the number
// grows with each move and none can hide in the time of another. Two moves away
// and back give the same status and another round.
func (t *Task) Round() int { return len(t.StatusHistory) }

// NobodyHoldsIt is the reason of the move that puts back to todo a task nobody holds.
const NobodyHoldsIt = "back to todo: nobody holds it"

// WorkMove is the status the work left the task in, and the move that did. The move to todo
// of a task nobody holds says nothing of the work: it is passed over.
func (t *Task) WorkMove() (status string, move *StatusChange) {
	n := len(t.StatusHistory)
	if n == 0 {
		return t.WorkStatus(), nil
	}
	if n > 1 && t.WorkStatus() == StatusTodo && t.StatusHistory[n-1].Reason == NobodyHoldsIt {
		return t.StatusHistory[n-1].From, &t.StatusHistory[n-2]
	}
	return t.WorkStatus(), &t.StatusHistory[n-1]
}

// StepFrom is the status a move of the task starts at: with fromWork, the one the work left it in
// and not the todo of a task nobody holds.
func (t *Task) StepFrom(fromWork bool) string {
	if left, _ := t.WorkMove(); fromWork && left != t.WorkStatus() {
		return left
	}
	return t.Status
}

// WorkRound is Round without the move to todo of a task nobody holds.
func (t *Task) WorkRound() int {
	if left, _ := t.WorkMove(); left != t.WorkStatus() {
		return t.Round() - 1
	}
	return t.Round()
}

// MovedSince: somebody moved the task after seen was read, also when it is in the
// same status again. What was decided about seen is no decision about it now.
func (t *Task) MovedSince(seen *Task) bool {
	return t.WorkStatus() != seen.WorkStatus() || t.Round() != seen.Round()
}
