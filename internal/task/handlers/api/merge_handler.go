// Package api — merge_handler.go exposes merging duplicate tasks.
package api

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task/model"
)

// Merger merges source tasks into a target task.
type Merger interface {
	Merge(ctx context.Context, targetID string, sourceIDs []string) (*model.Task, error)
}

// MergeHandler serves POST /api/v1/tasks/:id/merge.
type MergeHandler struct {
	merger Merger
}

// NewMergeHandler creates the handler.
func NewMergeHandler(m Merger) *MergeHandler { return &MergeHandler{merger: m} }

// RegisterRoutes registers the merge route on the protected group.
func (h *MergeHandler) RegisterRoutes(r fiber.Router) {
	r.Post("/api/v1/tasks/:id/merge", h.merge)
}

// MergeRequest lists the tasks to fold into the task in the URL.
type MergeRequest struct {
	SourceIDs []string `json:"sourceIds"`
}

func (h *MergeHandler) merge(c fiber.Ctx) error {
	var req MergeRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	t, err := h.merger.Merge(c.Context(), c.Params("id"), req.SourceIDs)
	if err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: toResponse(t)})
}
