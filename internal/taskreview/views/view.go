// Package views renders the PRD review block of the task page.
package views

import (
	"strings"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
)

// BlockView is what the PRD review block shows. Review is nil for a task no
// review applies to: the block is then not drawn at all.
type BlockView struct {
	TaskID string
	Review *taskmodel.PRDReview
	// CanReverse shows the reverse button: the verdict changed the task.
	CanReverse bool
	// CanAccept shows the accept button: a proposed scope waits for the owner.
	CanAccept bool
	// Now is the clock the "waiting" state is judged by (a pending review older
	// than its deadline no longer waits).
	Now time.Time
}

// Shown reports whether the block is drawn.
func (v *BlockView) Shown() bool { return v.Review != nil }

// URL is where the block loads from; ReverseURL is where the owner's reversal posts.
func (v *BlockView) URL() string        { return "/tasks/" + v.TaskID + "/review" }
func (v *BlockView) ReverseURL() string { return v.URL() + "/reverse" }

// AcceptURL is where the owner's accept of a proposed scope posts.
func (v *BlockView) AcceptURL() string { return v.URL() + "/accept" }

// Waiting is true while the review locks the task; the block then re-reads
// itself every 30 seconds.
func (v *BlockView) Waiting() bool { return v.Review.Awaiting(v.Now) }

// Triggers are the events the block reloads on: the task's live push, and a
// short poll while the review is still running (the verdict is written by the
// waiter, not by anyone looking at the page).
func (v *BlockView) Triggers() string {
	t := "fresh-refresh, task-panel from:body, task-panel-review-" + v.TaskID + " from:body, task-changed-" + v.TaskID + " from:body, poll-offline-5m from:body"
	if v.Waiting() {
		t += ", poll-30s from:body"
	}
	return t
}

// Chip is the state chip's text and colour class.
func (v *BlockView) Chip() (text, class string) {
	switch v.Review.State {
	case taskmodel.PRDReviewPending:
		if !v.Waiting() {
			return "NO VERDICT", "t-chip t-s-amber"
		}
		return "REVIEWING", "t-chip t-s-amber"
	case taskmodel.PRDReviewFits:
		return "FITS", "t-chip t-s-green"
	case taskmodel.PRDReviewPartly:
		return "PARTLY FITS", "t-chip t-s-amber"
	case taskmodel.PRDReviewNotNow:
		return "NOT NOW", "t-chip t-s-out"
	case taskmodel.PRDReviewAgainst:
		return "AGAINST THE GOALS", "t-chip t-s-red"
	case taskmodel.PRDReviewReversed:
		return "REVERSED", "t-chip t-s-out"
	}
	return "NOT REVIEWED", "t-chip t-s-out"
}

// ProposalText is the second look after a PRD change, or "" when there is none
// worth showing. The task was not moved by it.
func (v *BlockView) ProposalText() string {
	p := v.Review.Proposal
	if !p.Differs(v.Review.State) {
		return ""
	}
	return p.Reason
}

// ProposalChip and ProposalChipClass are the verdict the new PRD would give.
func (v *BlockView) ProposalChip() string {
	return strings.ToUpper(stateWords(v.Review.Proposal.State))
}

// ProposalChipClass colours the chip like the verdict chips are.
func (v *BlockView) ProposalChipClass() string {
	switch v.Review.Proposal.State {
	case taskmodel.PRDReviewFits:
		return "t-chip t-s-green"
	case taskmodel.PRDReviewAgainst:
		return "t-chip t-s-red"
	case taskmodel.PRDReviewPartly:
		return "t-chip t-s-amber"
	}
	return "t-chip t-s-out"
}

func stateWords(state string) string {
	switch state {
	case taskmodel.PRDReviewFits:
		return "it fits"
	case taskmodel.PRDReviewPartly:
		return "it partly fits"
	case taskmodel.PRDReviewNotNow:
		return "not now"
	case taskmodel.PRDReviewAgainst:
		return "against the goals"
	}
	return state
}

// Summary is one plain sentence on where the review stands.
func (v *BlockView) Summary() string {
	switch v.Review.State {
	case taskmodel.PRDReviewPending:
		if v.Waiting() {
			return "An independent reviewer is reading the task against the project PRD. Until it answers, an agent cannot claim it."
		}
		return "The review did not answer in time, so the task is not locked any more."
	case taskmodel.PRDReviewPartly:
		if v.Review.RewriteAccepted {
			return "You accepted the narrower scope; it is written to the task."
		}
		if v.CanAccept {
			return "Only part of it serves the goals. The task is unchanged until you accept the narrower scope below."
		}
		return "Only part of it serves the goals. The task is unchanged until the owner accepts a narrower scope."
	case taskmodel.PRDReviewNotNow:
		return "Parked in someday."
	case taskmodel.PRDReviewAgainst:
		return "Cancelled."
	case taskmodel.PRDReviewUnavailable:
		return "The review could not run, so the task was let through."
	case taskmodel.PRDReviewFits:
		return "Fits the goals."
	case taskmodel.PRDReviewReversed:
		return "You reversed the verdict."
	}
	return ""
}
