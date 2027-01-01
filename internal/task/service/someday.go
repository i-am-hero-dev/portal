// Package service — someday.go handles the built-in "someday" status
// (GTD someday/maybe at task level, HERO-147).
package service

import (
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// applySomeday parks t on the someday list. Rules:
//   - closed tasks (done, cancelled) are reopened first, so history reads
//     as a decision and not as a silent un-close;
//   - a task an agent holds cannot be parked from under it;
//   - started work (in_progress, review) needs a reason, so parking cannot
//     quietly hide work someone should have finished; the reason goes into
//     the status history (same field as a cancel reason).
func applySomeday(t *model.Task, reason *string) error {
	switch {
	case t.Status == model.StatusSomeday:
		return task.ErrAlreadySomeday
	case model.IsClosed(t.Status):
		return task.ErrSomedayClosed
	case t.Claim.ActiveAt(utc.Now()):
		return task.ErrSomedayHeld
	}
	r := ""
	if reason != nil {
		r = strings.TrimSpace(*reason)
	}
	if utf8.RuneCountInString(r) > maxCancelReason {
		return task.ErrSomedayReason
	}
	started := t.Status == model.StatusInProgress || t.Status == model.StatusReview
	if started && r == "" {
		return task.ErrSomedayReason
	}
	t.Status, t.CancelReason = model.StatusSomeday, ""
	return nil
}
