// Package mcpserver — tools_prd_review.go: the review of an agent-made task
// against the project PRD, as get_task shows it.
package mcpserver

import (
	"time"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// PRDReviewView is the task's review against the project PRD.
type PRDReviewView struct {
	// State: pending, fits, partly, not_now, against, reversed, unavailable or skipped.
	State string `json:"state"`
	// Awaiting is true while the review still locks claim_task.
	Awaiting bool `json:"awaiting,omitempty"`
	// Reason is the reviewer's explanation (or why the review could not run).
	Reason string `json:"reason,omitempty"`
	// OwnerAsked is the quote you gave when you created the task for the owner.
	// It is your unverified claim: it does not skip the review.
	OwnerAsked string `json:"owner_asked,omitempty"`
	// ProposedTitle and ProposedDescription are the reviewer's narrower scope of
	// a "partly" verdict. The task keeps its text until the owner accepts it
	// (ScopeAccepted).
	ProposedTitle       string `json:"proposed_title,omitempty"`
	ProposedDescription string `json:"proposed_description,omitempty"`
	ScopeAccepted       bool   `json:"scope_accepted,omitempty"`
	At                  string `json:"at,omitempty"`
	// Proposal is what the reviewer would say under a newer PRD; it moved nothing.
	Proposal *PRDProposalView `json:"proposal,omitempty"`
}

// PRDProposalView is the second look after the PRD changed.
type PRDProposalView struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// prdReviewView is nil for a task no review applies to.
func prdReviewView(t *taskmodel.Task) *PRDReviewView {
	r := t.PRDReview
	if r == nil {
		return nil
	}
	v := &PRDReviewView{State: r.State, Awaiting: r.Awaiting(utc.Now()), Reason: r.Reason, OwnerAsked: r.OwnerAsked}
	if r.State == taskmodel.PRDReviewPartly {
		v.ProposedTitle, v.ProposedDescription, v.ScopeAccepted = r.RewriteTitle, r.RewriteDescription, r.RewriteAccepted
	}
	if r.Proposal != nil && r.Proposal.State != taskmodel.PRDReviewUnavailable {
		v.Proposal = &PRDProposalView{State: r.Proposal.State, Reason: r.Proposal.Reason}
	}
	if !r.At.IsZero() {
		v.At = r.At.Format(time.RFC3339)
	}
	return v
}
