package view

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// HeldCandidates lists a project's tasks on hold.
type HeldCandidates interface {
	HeldInProject(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error)
}

// HeldHandler serves the "on hold" card of the project page.
type HeldHandler struct {
	projects ProjectByID
	tasks    HeldCandidates
	holds    task.Holds
}

// NewHeldHandler creates the handler.
func NewHeldHandler(projects ProjectByID, tasks HeldCandidates, holds task.Holds) *HeldHandler {
	return &HeldHandler{projects: projects, tasks: tasks, holds: holds}
}

// RegisterRoutes registers the card on the protected group.
func (h *HeldHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/held", h.card)
}

func (h *HeldHandler) card(c fiber.Ctx) error {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	tasks, err := h.tasks.HeldInProject(c.Context(), p.ID)
	if err != nil {
		return err
	}
	held, err := h.holds.Holds(c.Context(), tasks)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	v := views.NewHeldView(p.ID.Hex(), tasks, func(t *model.Task) *task.Held { return held[t.ID] })
	return views.Held(v).Render(c.Context(), c)
}
