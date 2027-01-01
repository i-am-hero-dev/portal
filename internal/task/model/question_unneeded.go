package model

import (
	"strings"

	"iamhero.dev/pkg/errx"
)

// MayEnd says why two models may not close q as no longer needed, nil when they may. That
// is for an access question alone, by the kind stored on it: named, the kind the caller
// gave, never makes one. It gives nobody the access: the question ends without an answer.
func (q *Question) MayEnd(named string) error {
	const ownerOnly = "only the owner closes it, on the task page. Two models close as no longer needed a question of kind " + KindAccess + " alone"
	switch {
	case q.AnsweredAt != nil:
		return errx.Conflict("question " + q.ID + " is already answered: read it with get_task")
	case !q.WaitsForOwner():
		return errx.Conflict("question " + q.ID + " is not with the owner: it is being sorted or went back to its asker")
	case q.AsksAgain != "":
		return errx.Forbidden("question " + q.ID + ": the owner asked for it again, so only the owner closes it, on the task page")
	case len(q.Commits) > 0 || q.Publish != nil:
		return errx.Forbidden("question " + q.ID + " approves commits or publishes: " + ownerOnly)
	case q.Kind == "":
		return errx.Forbidden("question " + q.ID + " was stored without a kind: " + ownerOnly)
	case q.Kind != KindAccess:
		return errx.Forbidden("question " + q.ID + " is of kind " + q.Kind + ": " + ownerOnly)
	case strings.TrimSpace(q.OwnerHands) == "":
		return errx.Forbidden("question " + q.ID + " does not say what only the owner can give (owner_hands): " + ownerOnly)
	case named != "" && named != KindAccess:
		return errx.Validation("question " + q.ID + " is of kind " + q.Kind + ", not " + named)
	}
	return nil
}

// ClosedBy says which two models closed q as no longer needed, "" for any other question,
// also for one that the system closed: that has nobody in RecordedBy.
func (q *Question) ClosedBy() string {
	if q.AnsweredWith != AnswerMoot || q.RecordedBy == "" {
		return ""
	}
	return "closed as no longer needed by " + q.Models()
}
