package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// States of a task's review against the project PRD.
const (
	// PRDReviewPending: an agent created the task and the review has not ended.
	PRDReviewPending = "pending"
	// PRDReviewFits: the task serves the project's goals; it stays todo.
	PRDReviewFits = "fits"
	// PRDReviewPartly: part of it serves them; the reviewer proposes a narrower
	// scope, which changes the task only when the owner accepts it.
	PRDReviewPartly = "partly"
	// PRDReviewNotNow: it is not for now; the task was parked in someday.
	PRDReviewNotNow = "not_now"
	// PRDReviewAgainst: it works against the goals; the task was cancelled.
	PRDReviewAgainst = "against"
	// PRDReviewUnavailable: the review could not finish; the task was let through.
	PRDReviewUnavailable = "unavailable"
	// PRDReviewReversed: the owner undid a verdict (the task was put back).
	PRDReviewReversed = "reversed"
	// PRDReviewSkipped is no longer set: an agent's claim that the owner asked
	// for a task does not skip the review (see OwnerAsked). The name stays so a
	// stored value, if any, still reads as a state that needs no review.
	PRDReviewSkipped = "skipped"
)

// PRDReviewDeadline is how long a pending review locks the task. A review that
// has not ended by then (the model is down, the waiter has no key, the
// workflow was lost) no longer blocks anyone: a task nobody can claim is worse
// than one that was not reviewed.
const PRDReviewDeadline = 30 * time.Minute

// PRDReview is the outcome of checking a task an agent created against the
// project PRD. Nil on a task that needs none (made by the owner, by the
// system, or in a project without a PRD).
type PRDReview struct {
	// State is one of the PRDReview* constants.
	State string `bson:"state" json:"state"`
	// Gen names the review run, so a late result of an older run (after the
	// owner reversed the verdict, or the PRD changed) cannot overwrite it.
	Gen string `bson:"gen,omitempty" json:"gen,omitempty"`
	// Reason is the reviewer's explanation, shown to the owner.
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
	// OwnerAsked is the agent's quote of the owner's request. It is the agent's
	// own claim, unverified: shown to the reviewer as such and to the owner, never
	// a reason to skip the review.
	OwnerAsked string `bson:"ownerAsked,omitempty" json:"ownerAsked,omitempty"`
	// At is when the review started (pending) or ended (a verdict).
	At time.Time `bson:"at" json:"at"`
	// RewriteTitle and RewriteDescription are the reviewer's proposed scope of
	// a "partly" verdict. They are shown to the owner and written to the task
	// only on the owner's accept.
	RewriteTitle       string `bson:"rewriteTitle,omitempty" json:"-"`
	RewriteDescription string `bson:"rewriteDescription,omitempty" json:"-"`
	// OriginalTitle and OriginalDescription are the text the agent wrote, kept
	// with a "partly" verdict so an accepted rewrite can be taken back.
	OriginalTitle       string `bson:"originalTitle,omitempty" json:"-"`
	OriginalDescription string `bson:"originalDescription,omitempty" json:"-"`
	// RewriteAccepted is true once the owner accepted a "partly" verdict's
	// proposed scope and it was written to the task.
	RewriteAccepted bool `bson:"rewriteAccepted,omitempty" json:"-"`
	// PRDAt is the time of the PRD this verdict was judged against. When the
	// PRD is saved later, the task is checked again (see Proposal). Nil on a
	// review that judged nothing (skipped, unavailable).
	PRDAt *time.Time `bson:"prdAt,omitempty" json:"-"`
	// Proposal is what the reviewer would say under a newer PRD. It only
	// proposes: the task keeps its status and text until the owner acts.
	Proposal *PRDProposal `bson:"proposal,omitempty" json:"proposal,omitempty"`
	// Applied is true once everything the verdict asks for (the status move,
	// the rewrite, the comment) is done.
	Applied bool `bson:"applied,omitempty" json:"applied,omitempty"`
}

// Awaiting reports whether the review still locks the task at now: it is
// pending and its deadline has not passed.
func (r *PRDReview) Awaiting(now time.Time) bool {
	return r != nil && r.State == PRDReviewPending && now.Before(r.At.Add(PRDReviewDeadline))
}

// PRDProposal is the answer of a second look at an open task after the PRD
// changed. It never moves the task.
type PRDProposal struct {
	// State is a verdict state (fits, partly, not_now, against).
	State  string    `bson:"state" json:"state"`
	Reason string    `bson:"reason,omitempty" json:"reason,omitempty"`
	At     time.Time `bson:"at" json:"at"`
	// PRDAt is the time of the PRD that was judged; the task is not looked at
	// again until the PRD is newer than this.
	PRDAt time.Time `bson:"prdAt" json:"-"`
}

// Differs reports whether the proposal says something the owner should see:
// the new PRD would not leave the task as it stands. A task that fits and
// still fits is not news.
func (p *PRDProposal) Differs(current string) bool {
	if p == nil || p.State == PRDReviewUnavailable {
		return false
	}
	if current == PRDReviewFits || current == PRDReviewUnavailable {
		return p.State != PRDReviewFits
	}
	return p.State != current
}

// PRDReviewProject names a project that has open reviewed tasks, with its tenant.
type PRDReviewProject struct {
	TenantID  string
	ProjectID bson.ObjectID
}
