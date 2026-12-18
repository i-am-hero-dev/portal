// Package highlight — handler.go: JSON endpoints for the task page script
// (static/js/highlight.js). Every route first checks the task through the
// task service, so tenant and token-area scoping apply.
package highlight

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// TaskChecker confirms the task exists for the caller and returns its ID.
type TaskChecker func(ctx context.Context, taskID string) (bson.ObjectID, error)

// Handler serves the highlight routes.
type Handler struct {
	svc  *Service
	task TaskChecker
}

// NewHandler creates the handler.
func NewHandler(svc *Service, task TaskChecker) *Handler { return &Handler{svc: svc, task: task} }

// RegisterRoutes mounts the routes on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/highlights", h.list)
	r.Post("/tasks/:id/highlights", h.add)
	r.Delete("/tasks/:id/highlights/:hid", h.remove)
}

// listOut is the GET response.
type listOut struct {
	Highlights []*Highlight `json:"highlights"`
}

func (h *Handler) list(c fiber.Ctx) error {
	oid, err := h.task(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	list, err := h.svc.List(c.Context(), oid)
	if err != nil {
		return err
	}
	return c.JSON(listOut{Highlights: list})
}

func (h *Handler) add(c fiber.Ctx) error {
	oid, err := h.task(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	var in Input
	if err = c.Bind().JSON(&in); err != nil {
		return errx.Validation("send JSON: {target, exact, prefix, suffix}")
	}
	hl, err := h.svc.Add(c.Context(), oid, in)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(hl)
}

func (h *Handler) remove(c fiber.Ctx) error {
	oid, err := h.task(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err := h.svc.Delete(c.Context(), oid, c.Params("hid")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
