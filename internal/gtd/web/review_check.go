// Package web — review_check.go is the "To check" block at the top of the
// weekly review (HERO-149): every task in status review and not on hold, i.e. handed over by
// an agent (or a person) and waiting for the owner's verdict. Oldest hand-over
// first, so nothing waits forever. The row checkbox closes it (the
// usual checkoff, which asks about open subtasks); Back returns it to
// in_progress for more work.
package web

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// ReviewTasks is one task block of the review (To check, Someday): the
// tasks as the same project groups the Next actions table uses, so a row
// looks and acts the same everywhere. Review rows carry their decision icons
// and age inside the row (TaskRow.Act), so a row is as tall as on Next actions.
type ReviewTasks struct {
	Groups []TaskGroup
	Count  int
}

// reviewBlocks are To check, the tasks in status review with the oldest
// hand-over first within each project, and Someday. The rows of both are filled
// together, so the second block costs no query of its own.
func (h *Handler) reviewBlocks(ctx context.Context, snap *gtd.Snapshot) (check, someday ReviewTasks) {
	toCheck := snap.Index.Apply(gtd.Filter{View: gtd.ViewToCheck})
	sort.SliceStable(toCheck, func(i, j int) bool { return handedAt(toCheck[i]).Before(handedAt(toCheck[j])) })
	parked := snap.Index.Apply(gtd.Filter{View: gtd.ViewSomeday})

	tasks := slices.Concat(toCheck, parked)
	rows := h.taskRows(ctx, tasks, snap)
	now := utc.Now()
	for i := range rows {
		asReviewRow(&rows[i], tasks[i], now)
	}
	n := len(toCheck)
	checkGroups := groupByProject(rows[:n], snap)
	groups := slices.Concat(checkGroups, groupByProject(rows[n:], snap))
	h.addProjectSteps(ctx, groups)
	return ReviewTasks{Groups: groups[:len(checkGroups)], Count: n},
		ReviewTasks{Groups: groups[len(checkGroups):], Count: len(parked)}
}

// asReviewRow gives a row of the weekly review its decision icons and age, by
// the task's own status: a task that has left review and someday gets none.
func asReviewRow(r *TaskRow, t *taskmodel.Task, now time.Time) {
	switch t.Status {
	case taskmodel.StatusReview:
		at := handedAt(t)
		r.Act = "check"
		r.Age = fmt.Sprintf("%dd", int(now.Sub(at).Hours()/24))
		r.AgeTitle = "In review since " + at.Format("Jan 2")
	case taskmodel.StatusSomeday:
		r.Act = "someday"
	}
}

// handedAt is when the task last changed status (entered review), falling
// back to its last update for old tasks without the denormalized field.
func handedAt(t *taskmodel.Task) time.Time {
	if t.LastStatusChangeAt != nil {
		return *t.LastStatusChangeAt
	}
	return t.UpdatedAt
}

// checkBack sends the task back for more work: review → in_progress.
func (h *Handler) checkBack(c fiber.Ctx) error {
	st := taskmodel.StatusInProgress
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{Status: &st}); err != nil {
		return err
	}
	// Not a reload: the row leaves at once and the blocks and the sidebar read
	// their counts again, while the page still knows this was one double click.
	changed(c)
	return c.SendString("")
}
