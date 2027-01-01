package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/views"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// listedTasks is how many of the tasks behind an estimate the help sheet names.
const listedTasks = 50

// TierViews resolves the tier of a task (tasktier service).
type TierViews interface {
	TaskView(ctx context.Context, t *taskmodel.Task) (tasktier.TaskView, error)
}

// EstimateHandler serves GET /tasks/:id/estimate, the "estimate" row of an open task.
type EstimateHandler struct {
	tasks     Tasks
	tiers     TierViews
	estimates spend.EstimateReader
}

// NewEstimate builds the handler.
func NewEstimate(tasks Tasks, tiers TierViews, r spend.EstimateReader) *EstimateHandler {
	return &EstimateHandler{tasks: tasks, tiers: tiers, estimates: r}
}

// RegisterRoutes adds the fragment to the session-protected group.
func (h *EstimateHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/estimate", h.row)
}

// row reads the stored numbers. A closed task has its real spend and a task
// without a tier has nothing to compare with: both get a hidden row.
func (h *EstimateHandler) row(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	v := &views.EstimateView{TaskID: t.ID.Hex()}
	if !taskmodel.IsClosed(t.Status) {
		tier, err := h.tiers.TaskView(c.Context(), t)
		if err != nil {
			return err
		}
		v.Version = tier.Version
		if v.Estimates, err = h.estimates.Estimates(c.Context(), t.ProjectID, tier.Effective.InSet(), listedTasks); err != nil {
			return err
		}
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.EstimateRow(v).Render(c.Context(), c)
}
