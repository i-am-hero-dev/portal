// Package web — review_someday.go is the Someday block of the weekly review
// (HERO-147): every parked idea, each with "Do it" (→ the workflow's first
// status, todo by default) and "Drop" (→ cancelled with a reason).
package web

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// somedayTasks lists the parked ideas of the working set as the shared
// task table data.
func (h *Handler) somedayTasks(ctx context.Context, snap *gtd.Snapshot) ReviewTasks {
	tasks := snap.Index.Apply(gtd.Filter{View: gtd.ViewSomeday})
	groups := h.taskGroups(ctx, tasks, snap)
	for gi := range groups {
		for ri := range groups[gi].Rows {
			groups[gi].Rows[ri].Act = "someday"
		}
	}
	return ReviewTasks{Groups: groups, Count: len(tasks)}
}

// somedayPromote is the decision to do it: someday → todo. The row leaves
// the block (empty swap) and the sidebar counts refresh.
func (h *Handler) somedayPromote(c fiber.Ctx) error {
	st := taskmodel.StatusTodo
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{Status: &st}); err != nil {
		return err
	}
	// Reload the page: the block counts, the empty state and the sidebar
	// badge all change, and a full redraw is simpler than OOB fragments.
	c.Set("HX-Refresh", "true")
	return c.SendString("")
}

// somedayDrop cancels the idea; the reason is required (like any cancel)
// so a later look can tell a dropped idea from a lost one.
func (h *Handler) somedayDrop(c fiber.Ctx) error {
	reason := strings.TrimSpace(c.FormValue("reason"))
	if reason == "" {
		return errx.Validation("say why the idea is dropped")
	}
	st := taskmodel.StatusCancelled
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{Status: &st, Reason: &reason}); err != nil {
		return err
	}
	// Reload the page: the block counts, the empty state and the sidebar
	// badge all change, and a full redraw is simpler than OOB fragments.
	c.Set("HX-Refresh", "true")
	return c.SendString("")
}
