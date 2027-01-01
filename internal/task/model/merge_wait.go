package model

import (
	"slices"
	"strings"
)

// A question that asks for a merge cannot be answered with one while the pull request
// conflicts: the work is on a session then, and the question stays open for the new head.

// NamedForMerge: an open question asks the owner to merge this pull request.
func (t *Task) NamedForMerge(repo string, number int) bool {
	return slices.ContainsFunc(t.Questions, func(q Question) bool { //nolint:gocritic // a few
		return q.WaitsForOwner() && q.MergePR != nil && q.MergePR.Number == number && strings.EqualFold(q.MergePR.Repo, repo)
	})
}

// AwaitsMergeOf: the task is on hold out of review for the owner to merge this one.
func (t *Task) AwaitsMergeOf(repo string, number int) bool {
	return t.Status == StatusHold && t.HeldFrom == StatusReview && t.NamedForMerge(repo, number)
}

// MergeOvertaken: q asks for a merge and the task went back for a conflict after that, so
// q puts no hold on it again: the new head has to be reviewed first.
func (t *Task) MergeOvertaken(q *Question) bool {
	return q.MergePR != nil && slices.ContainsFunc(t.StatusHistory, func(c StatusChange) bool { //nolint:gocritic // a few
		return c.ConflictBack && c.ChangedAt.After(q.AskedAt)
	})
}

// SetAside: q is overtaken and the work is not handed over again, so the task is on a
// session and q waits for nobody meanwhile.
func (t *Task) SetAside(q *Question) bool {
	return t.WorkStatus() != StatusReview && t.MergeOvertaken(q)
}

// ownerTurn: the question q waits for the owner now.
func (t *Task) ownerTurn(q *Question) bool { return q.WaitsForOwner() && !t.SetAside(q) }

// OwnerHolds counts the open questions that keep the work from being done now.
func (t *Task) OwnerHolds() int {
	n := 0
	for i := range t.Questions {
		if t.ownerTurn(&t.Questions[i]) {
			n++
		}
	}
	return n
}
