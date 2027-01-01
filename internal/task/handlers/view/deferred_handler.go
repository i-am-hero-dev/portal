package view

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// DeferredTasks lists a project's tasks that a defer date still hides.
type DeferredTasks interface {
	DeferredInProject(ctx context.Context, projectID bson.ObjectID, limit int) ([]*model.Task, error)
}

// ProjectByID loads a project with tenant and area scope; one the caller
// cannot see is not found.
type ProjectByID interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// DeferredHandler serves the "deferred" card of the project page.
type DeferredHandler struct {
	projects ProjectByID
	tasks    DeferredTasks
}

// NewDeferredHandler creates the handler.
func NewDeferredHandler(projects ProjectByID, tasks DeferredTasks) *DeferredHandler {
	return &DeferredHandler{projects: projects, tasks: tasks}
}

// RegisterRoutes registers the card on the protected group.
func (h *DeferredHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/deferred", h.card)
}

func (h *DeferredHandler) card(c fiber.Ctx) error {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	// One more than shown tells whether some are left out.
	tasks, err := h.tasks.DeferredInProject(c.Context(), p.ID, views.MaxDeferred+1)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.Deferred(views.NewDeferredView(p.ID.Hex(), tasks)).Render(c.Context(), c)
}
