// Package handlers serves the PRD review block of the task page and the
// owner's reversal of a verdict. The routes are on the session group only: an
// API token never reaches them, so an agent cannot overrule a verdict (the
// reverser refuses a non-person too, in case a route ever moves).
package handlers

import (
	"context"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskreview"
	"iamhero.dev/internal/taskreview/views"
	"iamhero.dev/pkg/utc"
)

// Tasks loads a task by id; the task service answers it, so the tenant and a
// token's area limits apply.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Reverse undoes a verdict at the owner's request.
type Reverse interface {
	Reverse(ctx context.Context, t *taskmodel.Task) error
	Accept(ctx context.Context, t *taskmodel.Task) error
}

var _ Reverse = (*taskreview.Reverser)(nil)

// Handler serves the block.
type Handler struct {
	tasks   Tasks
	reverse Reverse
}

// New creates the handler.
func New(tasks Tasks, reverse Reverse) *Handler {
	return &Handler{tasks: tasks, reverse: reverse}
}

// RegisterRoutes mounts the block on the session group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/review", h.block)
	r.Post("/tasks/:id/review/reverse", h.reverseVerdict)
	r.Post("/tasks/:id/review/accept", h.acceptScope)
}

func (h *Handler) block(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return h.renderBlock(c, t)
}

// reverseVerdict puts the task back as the agent made it. A refusal (nothing
// to reverse, the review changed meanwhile) is a 4xx the page shows above the form.
func (h *Handler) reverseVerdict(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.reverse.Reverse(c.Context(), t); err != nil {
		return err
	}
	// The task changed; read it again so the block shows the stored state.
	if t, err = h.tasks.GetByID(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return h.renderBlock(c, t)
}

// acceptScope writes the reviewer's proposed scope to the task.
func (h *Handler) acceptScope(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.reverse.Accept(c.Context(), t); err != nil {
		return err
	}
	if t, err = h.tasks.GetByID(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return h.renderBlock(c, t)
}

func (h *Handler) renderBlock(c fiber.Ctx, t *taskmodel.Task) error {
	bv := &views.BlockView{TaskID: t.ID.Hex(), Review: t.PRDReview, CanReverse: taskreview.Reversible(t), CanAccept: taskreview.Acceptable(t), Now: utc.Now()}
	return render(c, views.Block(bv))
}

func render(c fiber.Ctx, comp templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return comp.Render(c.Context(), c)
}
