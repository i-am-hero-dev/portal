// Package web — peek.go serves the task detail panel shown beside a list on
// wide screens (the third column of docs/mockups/terminal.html).
package web

import (
	"github.com/gofiber/fiber/v3"

	taskviews "iamhero.dev/internal/task/views"
)

// peek renders the header of the detail panel (key, title, project and
// the inline editors of title, status, type and priority - the same
// components as the task page, so edits work the same here) and loads the existing task side sheet (/tasks/:id/sheet: schedule,
// activity, agent, debug) into it. A click on a list row fetches this into
// #t-detail instead of leaving the list; the full page stays one link away.
func (h *Handler) peek(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	snap, err := h.gtd.Snapshot(c.Context())
	if err != nil {
		return err
	}
	row := []TaskRow{rowFor(t, snap)}
	h.addLiveness(c.Context(), row)
	h.addDelivery(c.Context(), row)
	return render(c, PeekPanel(row[0], taskviews.FromModel(t)))
}
