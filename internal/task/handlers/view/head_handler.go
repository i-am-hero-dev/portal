// Package view — head_handler.go serves the live head of the task page.
package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task/views"
)

// head renders #task-head (title, status, type, priority, assignee, dates
// and the delivery line) for its push refresh: an agent that moves the task
// over MCP changes what an open page shows within a couple of seconds
// (HERO-320). It lives on the delivery handler so the delivery line comes
// in the same response: a lazily loaded slot inside a swapped head either
// jumped or went stale (HERO-320 UI review).
func (h *DeliveryHandler) head(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	item := withParent(c.Context(), h.tasks, t)
	item.AssigneeName = assigneeName(c.Context(), h.people, h.log, item.AssigneeID)
	addHold(c.Context(), h.holds, h.log, t, &item)
	return renderTempl(c, views.TaskHeadLive(item, h.view(c.Context(), t)))
}
