package model

import (
	"errors"
	"regexp"
	"slices"
	"time"
)

// maxHeldText is how many characters may say what a task waits for.
const maxHeldText = 200

var heldCommit = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// checkWaitsFor: only a back waits, and only for what comes by itself.
func (r *Review) checkWaitsFor() error {
	w := r.WaitsFor
	if w == nil {
		return nil
	}
	if r.Verdict != ReviewBack {
		return errors.New("waits_for goes only with the verdict back")
	}
	if len([]rune(w.Text)) > maxHeldText {
		return errors.New("waits_for.text is too long, max 200 characters")
	}
	switch w.Kind {
	case HeldDeploy:
		if !heldCommit.MatchString(w.Ref) {
			return errors.New("waits_for with kind deploy needs ref: the commit that has to be live, 7 to 40 hex characters")
		}
	case HeldWindow:
		if w.Text == "" || w.Until == nil {
			return errors.New("waits_for with kind prod_window needs text (what is measured) and until (when the measurement ends)")
		}
	default:
		return errors.New("waits_for.kind must be deploy or prod_window")
	}
	return nil
}

// MayWaitForBack: the task is in progress and on hold already, or a review sent it there.
// The verdicts of any other task in progress need not be read.
func (t *Task) MayWaitForBack() bool {
	if t.WorkStatus() != StatusInProgress {
		return false
	}
	n := len(t.StatusHistory)
	return t.Status == StatusHold || n > 0 && t.StatusHistory[n-1].To == StatusInProgress && t.StatusHistory[n-1].From != StatusTodo
}

// BackWaits is what the task waits for because its newest verdict that counts is a back
// that says so, nil when there is none, its time is over, or the work was handed over
// again since, with a report or only by a move to review. comments are oldest first.
func (t *Task) BackWaits(comments []*Comment, now time.Time) *HeldReason {
	last, _, again := LastVerdict(comments)
	if last == nil || again || last.Review.Verdict != ReviewBack || last.Review.WaitsFor == nil {
		return nil
	}
	if slices.ContainsFunc(t.StatusHistory, func(c StatusChange) bool { return c.To == StatusReview && c.ChangedAt.After(last.CreatedAt) }) {
		return nil
	}
	w := *last.Review.WaitsFor
	if w.Until != nil && !w.Until.After(now) {
		return nil
	}
	if w.Kind == HeldWindow {
		w.Ref = last.ID.Hex() // so that lifting it says nothing about the window of a later back
	}
	return &w
}
