// Package handlers serves the reviews row of the task page.
package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/views"
	taskmodel "iamhero.dev/internal/task/model"
)

// Tasks loads a task with tenant and area scope: the reviews of a task the
// caller cannot see are never read.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Handler serves GET /tasks/:id/reactions.
type Handler struct {
	Tasks   Tasks
	Records reaction.ByTask
}

// RegisterRoutes adds the route to the session group.
func (h *Handler) RegisterRoutes(r fiber.Router) { r.Get("/tasks/:id/reactions", h.row) }

func (h *Handler) row(c fiber.Ctx) error {
	t, err := h.Tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	rs, err := h.Records.ByTask(c.Context(), t.ID)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
	return views.Row(&views.RowView{TaskID: t.ID.Hex(), Records: rs}).Render(c.Context(), c.Response().BodyWriter())
}
