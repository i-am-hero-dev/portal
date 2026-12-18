// Package web — review_check.go is the "To check" block at the top of the
// weekly review (HERO-149): every task in status review, i.e. handed over by
// an agent (or a person) and waiting for the owner's verdict. Oldest hand-over
// first, so nothing waits forever. The row checkbox closes it (the
// usual checkoff, which asks about open subtasks); Back returns it to
// in_progress for more work.
package web

import (
	"context"
	"fmt"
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

// toCheckTasks lists tasks in status review, oldest hand-over first within
// each project group (groups are ordered by project name like every list).
func (h *Handler) toCheckTasks(ctx context.Context, snap *gtd.Snapshot) ReviewTasks {
	tasks := snap.Index.Apply(gtd.Filter{View: gtd.ViewToCheck})
	sort.SliceStable(tasks, func(i, j int) bool { return handedAt(tasks[i]).Before(handedAt(tasks[j])) })
	since := make(map[string]time.Time, len(tasks))
	for _, t := range tasks {
		since[t.ID.Hex()] = handedAt(t)
	}
	groups := h.taskGroups(ctx, tasks, snap)
	now := utc.Now()
	for gi := range groups {
		for ri := range groups[gi].Rows {
			r := &groups[gi].Rows[ri]
			r.Act = "check"
			at := since[r.ID]
			r.Age = fmt.Sprintf("%dd", int(now.Sub(at).Hours()/24))
			r.AgeTitle = "In review since " + at.Format("Jan 2")
		}
	}
	return ReviewTasks{Groups: groups, Count: len(tasks)}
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
	// Reload the page: the block counts, the empty state and the sidebar
	// badge all change, and a full redraw is simpler than OOB fragments.
	c.Set("HX-Refresh", "true")
	return c.SendString("")
}
