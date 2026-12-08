// Package view — reference_handler.go handles HTMX endpoints for external references.
// Follows the same pattern as comment_handler.go: separate handler file, uses taskSvc interface.
package view

import (
	"go.uber.org/zap"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
)

// ReferenceHandler renders reference-related HTMX partials.
type ReferenceHandler struct {
	taskSvc task.Service
	log     *zap.Logger
}

// NewReferenceHandler creates a new reference view handler.
func NewReferenceHandler(taskSvc task.Service, log *zap.Logger) *ReferenceHandler {
	return &ReferenceHandler{taskSvc: taskSvc, log: log}
}

// RegisterRoutes registers reference view routes on a protected group.
func (h *ReferenceHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/tab/related", h.tabRelated)
	r.Post("/tasks/:id/references", h.addReference)
	r.Delete("/tasks/:id/references", h.removeReference)
}

// tabRelated loads the task and renders the Related tab with references.
func (h *ReferenceHandler) tabRelated(c fiber.Ctx) error {
	taskID := c.Params("id")
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	item := views.FromModel(t)
	return renderTempl(c, views.TaskTabsSection(item, "related"))
}

// addReference creates a reference and returns the updated tab section.
func (h *ReferenceHandler) addReference(c fiber.Ctx) error {
	taskID := c.Params("id")
	rawURL := c.FormValue("url")
	label := c.FormValue("label")

	if _, err := h.taskSvc.AddReference(c.Context(), taskID, rawURL, label); err != nil {
		return err
	}

	return h.renderRelatedTab(c, taskID)
}

// removeReference removes a reference by URL and returns the updated tab section.
func (h *ReferenceHandler) removeReference(c fiber.Ctx) error {
	taskID := c.Params("id")
	rawURL := c.FormValue("url")

	if err := h.taskSvc.RemoveReference(c.Context(), taskID, rawURL); err != nil {
		return err
	}

	return h.renderRelatedTab(c, taskID)
}

// renderRelatedTab re-fetches the task and renders the full Related tab.
func (h *ReferenceHandler) renderRelatedTab(c fiber.Ctx, taskID string) error {
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	item := views.FromModel(t)
	return renderTempl(c, views.TaskTabsSection(item, "related"))
}
