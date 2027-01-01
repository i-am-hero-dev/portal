package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Values is what the task tier routes need of the tier service.
type Values interface {
	TaskView(ctx context.Context, t *taskmodel.Task) (tasktier.TaskView, error)
	SetOwner(ctx context.Context, t *taskmodel.Task, name, reason string) error
}

// Tasks loads a task by id; the task service answers it, so the tenant and a
// token's area limits apply.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Predictions is what the Tier block needs of the tier prediction: the state
// of the latest run, and the owner's request to predict again. Optional: a hub
// with the prediction off has no button and no line.
type Predictions interface {
	// Status is the one-line state of the task's latest prediction ("" = none).
	// busy: the run is still working, the block re-reads itself until it ends.
	Status(ctx context.Context, taskID string) (text string, busy bool, err error)
	// Predict starts a new prediction of the task.
	Predict(ctx context.Context, t *taskmodel.Task) error
}

// WithPredictions adds the prediction line and the "predict again" button.
func (h *Handler) WithPredictions(p Predictions) *Handler {
	h.predict = p
	return h
}

// WithTasks adds the task Tier block routes. They live on the session group
// only: an API token never reaches them, so an agent has no way to set a tier
// (the service refuses an agent too, in case a route ever moves).
func (h *Handler) WithTasks(tasks Tasks, values Values) *Handler {
	h.tasks, h.values = tasks, values
	return h
}

// registerTaskRoutes mounts the panel; a hub without tasks wired has none.
// GET /tasks/:id/tier is the full page (the phone's way in); the panel, which
// the modal loads and refreshes, and the header row have their own paths, so
// a link and a fragment never share an address.
func (h *Handler) registerTaskRoutes(r fiber.Router) {
	if h.tasks == nil || h.values == nil {
		return
	}
	r.Get("/tasks/:id/tier", h.taskPage)
	r.Get("/tasks/:id/tier/panel", h.taskBlock)
	r.Get("/tasks/:id/tier/row", h.taskRow)
	r.Post("/tasks/:id/tier", h.taskSetOwner)
	if h.predict != nil {
		r.Post("/tasks/:id/tier/predict", h.taskPredict)
	}
}

// taskPredict starts a new prediction at the owner's request. A person only: it
// is on the session group, and the starter writes nothing itself.
func (h *Handler) taskPredict(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.predict.Predict(c.Context(), t); err != nil {
		return errx.Internal("the prediction could not be started").Wrap(err)
	}
	return h.renderTaskBlock(c, t)
}

// taskBlock renders the Tier block of a task.
func (h *Handler) taskBlock(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	bv, err := h.blockView(c, t)
	if err != nil {
		return err
	}
	return render(c, views.TaskBlock(bv))
}

// taskSetOwner sets or clears the owner's tier from the picker. A name outside
// the set is a 422 listing the allowed ones; app.js shows it above the form.
func (h *Handler) taskSetOwner(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.values.SetOwner(c.Context(), t, c.FormValue("tier"), "set on the task page"); err != nil {
		return err
	}
	return h.renderTaskBlock(c, t)
}

// taskPage renders the panel as a page of its own.
func (h *Handler) taskPage(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	bv, err := h.blockView(c, t)
	if err != nil {
		return err
	}
	return render(c, views.TierPage(bv))
}

// taskRow renders the tier row of the task header.
func (h *Handler) taskRow(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	bv, err := h.blockView(c, t)
	if err != nil {
		return err
	}
	return render(c, views.TierRow(bv))
}

// renderTaskBlock answers the panel after a change (a pick, a new prediction).
// It tells the header row to re-read itself: the row sits outside the panel.
func (h *Handler) renderTaskBlock(c fiber.Ctx, t *taskmodel.Task) error {
	bv, err := h.blockView(c, t)
	if err != nil {
		return err
	}
	if c.Method() == fiber.MethodPost {
		c.Set("HX-Trigger", "tier-changed")
	}
	return render(c, views.TaskBlock(bv))
}

// blockView reads what the panel, the row and the page show.
func (h *Handler) blockView(c fiber.Ctx, t *taskmodel.Task) (*views.TaskBlockView, error) {
	ctx := tasktier.WithRenderMemo(c.Context())
	v, err := h.values.TaskView(ctx, t)
	if err != nil {
		return nil, errx.Internal("the task tier could not be read").Wrap(err)
	}
	bv := &views.TaskBlockView{TaskID: t.ID.Hex(), ProjectID: t.ProjectID.Hex(), TaskKey: t.Key, Title: t.Title, View: v}
	if h.predict != nil {
		bv.CanPredict = v.Effective.Applies
		// A failed read of the status only hides the line; the block still works.
		if bv.Prediction, bv.PredictionBusy, err = h.predict.Status(ctx, bv.TaskID); err != nil {
			logctx.L(ctx, h.log).Warn("read tier prediction status", zap.String("task", bv.TaskID), zap.Error(err))
		}
	}
	return bv, nil
}
