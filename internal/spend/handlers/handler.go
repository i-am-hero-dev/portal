// Package handlers serves the spend row of the task page.
package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/views"
	taskmodel "iamhero.dev/internal/task/model"
)

// Tasks loads a task with tenant and area scope; a task the caller cannot
// see is not found, so its spend is never read.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Handler serves GET /tasks/:id/spend.
type Handler struct {
	tasks Tasks
	spend spend.Reader
}

// New builds the handler.
func New(tasks Tasks, r spend.Reader) *Handler { return &Handler{tasks: tasks, spend: r} }

// RegisterRoutes adds the fragment to the session-protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/spend", h.row)
}

func (h *Handler) row(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	s, err := h.spend.ForTask(c.Context(), t.ID)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.Row(&views.RowView{TaskID: t.ID.Hex(), ProjectID: t.ProjectID.Hex(), Spend: s}).Render(c.Context(), c)
}
