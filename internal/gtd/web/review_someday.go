// Package web — review_someday.go is the Someday block of the weekly review
// (HERO-147): every parked idea, each with "Do it" (→ the workflow's first
// status, todo by default) and "Drop" (→ cancelled with a reason).
package web

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SomedayRow is one parked idea in the review.
type SomedayRow struct {
	ID, Key, Title string
}

// somedayRows lists the parked ideas of the working set, oldest view order.
func somedayRows(idx *gtd.Index) []SomedayRow {
	tasks := idx.Apply(gtd.Filter{View: gtd.ViewSomeday})
	out := make([]SomedayRow, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, SomedayRow{ID: t.ID.Hex(), Key: t.Key, Title: t.Title})
	}
	return out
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
