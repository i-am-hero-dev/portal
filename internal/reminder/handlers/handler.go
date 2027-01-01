// Package handlers exposes reminders as a JSON API.
package handlers

import (
	"github.com/gofiber/fiber/v3"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
)

// Handler serves reminder endpoints.
type Handler struct {
	svc      reminder.Service
	sessions SessionLister // nil = the card has no form
	runs     RunLookup     // nil = started messages do not show their run
}

// New creates the handler.
func New(svc reminder.Service) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers the API on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/tasks/:id/reminders", h.list)
	r.Post("/api/v1/tasks/:id/reminders", h.create)
	r.Put("/api/v1/reminders/:id/enabled", h.setEnabled)
	r.Delete("/api/v1/reminders/:id", h.delete)
}

// CreateReminderRequest is the body of POST /api/v1/tasks/:id/reminders.
type CreateReminderRequest struct {
	Cron    string `json:"cron"`
	Channel string `json:"channel"`
	Target  string `json:"target"`
	Message string `json:"message"`
	// At and SessionID are for channel "session": one time (RFC 3339) or a
	// cron, and the session that receives the message.
	At        string `json:"at"`
	SessionID string `json:"sessionID"`
}

// SetEnabledRequest is the body of PUT /api/v1/reminders/:id/enabled.
type SetEnabledRequest struct {
	Enabled bool `json:"enabled"`
}

// ReminderResponse wraps one reminder.
type ReminderResponse struct {
	Data *model.Reminder `json:"data"`
}

// ReminderListResponse wraps a task's reminders.
type ReminderListResponse struct {
	Data []*model.Reminder `json:"data"`
}

func (h *Handler) list(c fiber.Ctx) error {
	list, err := h.svc.ListByTask(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(ReminderListResponse{Data: list})
}

func (h *Handler) create(c fiber.Ctx) error {
	var req CreateReminderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	at, err := reminder.ParseAt(req.At)
	if err != nil {
		return err
	}
	r, err := h.svc.Create(c.Context(), &reminder.CreateInput{
		TaskID: c.Params("id"), Cron: req.Cron, Channel: req.Channel, Target: req.Target, Message: req.Message,
		At: at, SessionID: req.SessionID,
		// A token is an agent; the owner's browser is not limited.
		ProjectOnly: tokenhandlers.TokenFromContext(c.Context()) != nil,
	})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(ReminderResponse{Data: r})
}

func (h *Handler) setEnabled(c fiber.Ctx) error {
	var req SetEnabledRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	r, err := h.svc.SetEnabled(c.Context(), c.Params("id"), req.Enabled)
	if err != nil {
		return err
	}
	return c.JSON(ReminderResponse{Data: r})
}

func (h *Handler) delete(c fiber.Ctx) error {
	if err := h.svc.Delete(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
