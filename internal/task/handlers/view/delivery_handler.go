// Package view — delivery_handler.go serves the delivery line of the task
// page (HERO-101): where the task's work is on its way to users.
package view

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
)

// DeliveryReader is the part of the delivery service the task page needs;
// an interface so the handler does not depend on the concrete service.
type DeliveryReader interface {
	Get(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
}

// DeliveryHandler renders #task-delivery.
type DeliveryHandler struct {
	tasks task.Service
	recs  DeliveryReader
	log   *zap.Logger
	// people names the assignee in the live head; nil shows "member".
	people task.People
	// holds tells what a task waits for; nil shows nothing.
	holds task.Holds
}

// NewDeliveryHandler creates the handler.
func NewDeliveryHandler(tasks task.Service, recs DeliveryReader, log *zap.Logger) *DeliveryHandler {
	return &DeliveryHandler{tasks: tasks, recs: recs, log: log}
}

// RegisterRoutes registers the route on a protected group.
func (h *DeliveryHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/delivery", h.show)
	r.Get("/tasks/:id/head", h.head) // HERO-320: live head of the task page
}

// show renders the line. The task is loaded through the scoped task service
// first (tenant and token-area scoping), then the record is looked up by its
// ID only. No record renders nothing; a storage failure is logged and also
// renders nothing, because a missing hint must not break the task page.
func (h *DeliveryHandler) show(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.DeliveryFragment(t.ID.Hex(), h.view(c.Context(), t)))
}

// view returns the delivery line of t, or nil when there is no record or
// the store failed (logged: a missing hint must not break the task page).
func (h *DeliveryHandler) view(ctx context.Context, t *taskmodel.Task) *views.DeliveryView {
	rec, err := h.recs.Get(ctx, t.ID)
	switch {
	case err == nil:
		return views.NewDeliveryView(rec, t.WorkStatus())
	case !errors.Is(err, delivery.ErrNotFound):
		logctx.L(ctx, h.log).Warn("delivery record unavailable", zap.String("taskID", t.ID.Hex()), zap.Error(err))
	}
	return nil
}
