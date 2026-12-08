// Package web — review_check.go is the "To check" block at the top of the
// weekly review (HERO-149): every task in status review, i.e. handed over by
// an agent (or a person) and waiting for the owner's verdict. Oldest hand-over
// first, so nothing waits forever. Done closes it; Back returns it to
// in_progress for more work.
package web

import (
	"sort"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// CheckRow is one task waiting for the owner's check.
type CheckRow struct {
	ID, Key, Title string
	// Since is when it entered review ("Nov 29"), from the last status change.
	Since string
}

// toCheckRows lists tasks in status review, oldest hand-over first.
func toCheckRows(idx *gtd.Index) []CheckRow {
	tasks := idx.Apply(gtd.Filter{View: gtd.ViewToCheck})
	sort.SliceStable(tasks, func(i, j int) bool { return handedAt(tasks[i]).Before(handedAt(tasks[j])) })
	out := make([]CheckRow, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, CheckRow{ID: t.ID.Hex(), Key: t.Key, Title: t.Title, Since: handedAt(t).Format("Jan 2")})
	}
	return out
}

// handedAt is when the task last changed status (entered review), falling
// back to its last update for old tasks without the denormalized field.
func handedAt(t *taskmodel.Task) time.Time {
	if t.LastStatusChangeAt != nil {
		return *t.LastStatusChangeAt
	}
	return t.UpdatedAt
}

// checkDone accepts the work: review → done. Checkoff lets the owner close
// from review whatever the workflow says; open subtasks still ask first
// (HERO-131) through the usual X-Error message.
func (h *Handler) checkDone(c fiber.Ctx) error {
	st := taskmodel.StatusDone
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{Status: &st, Checkoff: true}); err != nil {
		return err
	}
	// Reload the page: the block counts, the empty state and the sidebar
	// badge all change, and a full redraw is simpler than OOB fragments.
	c.Set("HX-Refresh", "true")
	return c.SendString("")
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
