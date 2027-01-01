// Package inbox — handlers.go exposes the inbox as a JSON API.
package inbox

import (
	"github.com/gofiber/fiber/v3"

	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// Handler serves /api/v1/inbox.
type Handler struct {
	svc *Service
}

// NewHandler creates the handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers the inbox API on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/inbox", h.list)
	r.Post("/api/v1/inbox", h.capture)
	r.Post("/api/v1/inbox/:id/process", h.process)
	r.Delete("/api/v1/inbox/:id", h.discard)
}

// CaptureRequest is the body of POST /api/v1/inbox.
type CaptureRequest struct {
	Content string `json:"content"`
}

// ProcessRequest is the body of POST /api/v1/inbox/:id/process.
type ProcessRequest struct {
	ProjectID   string   `json:"projectID"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	DeferUntil  string   `json:"deferUntil"`
	DeferReason string   `json:"deferReason"`
	DueAt       string   `json:"dueAt"`
	Flagged     bool     `json:"flagged"`
	Tags        []string `json:"tags"`
}

// ItemResponse wraps one inbox item.
type ItemResponse struct {
	Data *thoughtmodel.Thought `json:"data"`
}

// ListResponse wraps the inbox.
type ListResponse struct {
	Data []*thoughtmodel.Thought `json:"data"`
}

// ProcessedResponse returns the task the item became.
type ProcessedResponse struct {
	Data *taskmodel.Task `json:"data"`
}

func (h *Handler) list(c fiber.Ctx) error {
	items, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(ListResponse{Data: items})
}

func (h *Handler) capture(c fiber.Ctx) error {
	var req CaptureRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	item, err := h.svc.Capture(c.Context(), req.Content, thoughtmodel.SourceAPI)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(ItemResponse{Data: item})
}

func (h *Handler) process(c fiber.Ctx) error {
	var req ProcessRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	t, err := h.svc.Process(c.Context(), c.Params("id"), &ProcessInput{
		ProjectID: req.ProjectID, Title: req.Title, Description: req.Description,
		DeferUntil: req.DeferUntil, DeferReason: req.DeferReason, DueAt: req.DueAt, Flagged: req.Flagged, Tags: req.Tags,
	})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(ProcessedResponse{Data: t})
}

func (h *Handler) discard(c fiber.Ctx) error {
	if err := h.svc.Discard(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
