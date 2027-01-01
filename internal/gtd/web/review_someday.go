// Package web — review_someday.go is the Someday block of the weekly review
// (HERO-147): every parked idea, each with "Do it" (→ the workflow's first
// status, todo by default) and "Drop" (→ cancelled with a reason).
package web

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// somedayPromote is the decision to do it: someday → todo. The row leaves
// the block (empty swap) and the sidebar counts refresh.
func (h *Handler) somedayPromote(c fiber.Ctx) error {
	st := taskmodel.StatusTodo
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{Status: &st}); err != nil {
		return err
	}
	// Not a reload: the row leaves at once and the blocks and the sidebar read
	// their counts again, while the page still knows this was one double click.
	changed(c)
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
	// After the swap: until then the form has the focus and holds the block's refresh.
	c.Set("HX-Trigger-After-Swap", "gtd-changed")
	return c.SendString("")
}
