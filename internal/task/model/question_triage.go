package model

import "time"

// QuestionTriage records how a question was sorted before the owner saw it. An
// agent's question starts as pending; a model then decides whether the agent
// can settle it itself (returned) or it is the owner's (owner). Whatever goes
// wrong on the way ends as owner: a question is never lost to a failure.
type QuestionTriage struct {
	State string `bson:"state" json:"state"`
	// Decision is why it ended in State, one of the Triage* decisions below.
	Decision string `bson:"decision,omitempty" json:"decision,omitempty"`
	// Reason is one or two sentences. Written by the model (untrusted text)
	// unless Decision is TriageSkipped.
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
	// DuplicateTask and DuplicateID name the open question this one repeats.
	DuplicateTask string `bson:"duplicateTask,omitempty" json:"duplicateTask,omitempty"`
	DuplicateID   string `bson:"duplicateID,omitempty"   json:"duplicateID,omitempty"`
	// Model is the model that decided; empty when none did.
	Model string    `bson:"model,omitempty" json:"model,omitempty"`
	At    time.Time `bson:"at"              json:"at"`
	// TakenAt is when the owner took a returned question back to answer it
	// themselves. Decision and Reason stay, to see where the sorting was wrong.
	TakenAt *time.Time `bson:"takenAt,omitempty" json:"takenAt,omitempty"`
}

// States of a triage.
const (
	TriagePending  = "pending"
	TriageReturned = "returned"
	TriageOwner    = "owner"
)

// Decisions of a triage.
const (
	// TriageSelf: the agent can settle it by a test, a comparison or a rule.
	TriageSelf = "self"
	// TriageDuplicate: the same question is already open on another task.
	TriageDuplicate = "duplicate"
	// TriageNeedsOwner: only the owner can decide it.
	TriageNeedsOwner = "needs_owner"
	// TriageSkipped: nothing decided (daily limit, a failure, a timeout), so
	// the question went to the owner.
	TriageSkipped = "skipped"
)

// InTriage reports whether the question is being sorted right now.
func (q *Question) InTriage() bool {
	return q.AnsweredAt == nil && q.Triage != nil && q.Triage.State == TriagePending
}

// Returned reports whether the question went back to its asker, who continues
// with the recommendation as the default.
func (q *Question) Returned() bool {
	return q.AnsweredAt == nil && q.Triage != nil && q.Triage.State == TriageReturned
}

// WaitsForOwner reports whether the question is in the owner's inbox.
func (q *Question) WaitsForOwner() bool { return q.Open() && !q.InTriage() }
