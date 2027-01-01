package views

import (
	"time"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task/model"
)

// ChecksView is the "checked by" row of the task header.
type ChecksView struct {
	TaskID string
	Rows   []CheckRow
}

// CheckRow is one task that checks this one.
type CheckRow struct {
	Key, Title string
	// State is the chip text ("check due 2026-12-20"), Class its colour.
	State, Class string
}

// NewChecksView builds the row from the checks in display order.
func NewChecksView(taskID string, checks []*model.Task, now time.Time) *ChecksView {
	v := &ChecksView{TaskID: taskID}
	for _, t := range checks {
		state, class := checkState(t, now)
		v.Rows = append(v.Rows, CheckRow{Key: t.Key, Title: t.Title, State: state, Class: class})
	}
	return v
}

// URL is the row's own address (refresh).
func (v *ChecksView) URL() string { return "/tasks/" + v.TaskID + "/checks" }

// triggers: the row shows other tasks, so it cannot wait for the push of this
// one; "gtd-changed" comes after a change of any task.
func (v *ChecksView) triggers() string {
	return "gtd-changed from:body delay:1s, " + offlinePoll
}

// checkState says when a check is due or how it ended, and the chip colour.
func checkState(t *model.Task, now time.Time) (state, class string) {
	switch {
	case t.Status == model.StatusCancelled:
		return "check cancelled", chipNeutral
	case model.IsClosed(t.Status):
		if t.CompletedAt != nil {
			return "check done " + deferDate(t.CompletedAt.UTC().Truncate(24*time.Hour)), "t-s-green"
		}
		return "check done", "t-s-green"
	case model.IsParked(t.Status):
		return "check someday", chipNeutral
	case gtd.IsOverdue(t.DueAt, now):
		return "check overdue " + deferDate(*t.DueAt), chipLate
	case t.DueAt != nil:
		return "check due " + deferDate(*t.DueAt), "t-s-amber"
	case t.DeferUntil != nil && t.DeferUntil.After(now):
		return "check from " + deferDate(*t.DeferUntil), chipNeutral
	}
	return "check open", chipNeutral
}

const (
	chipNeutral = "t-s-out" // an outlined chip: a state that asks for nothing
	chipLate    = "t-s-red"
)
