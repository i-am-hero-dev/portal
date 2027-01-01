// Package api — comment_handler.go exposes task comments as JSON so agents
// can report progress and blockers through the API.
package api

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// CommentHandler serves /api/v1/tasks/:id/comments.
type CommentHandler struct {
	svc task.CommentService
	log *zap.Logger
}

// NewCommentHandler creates the comment API handler.
func NewCommentHandler(svc task.CommentService, log *zap.Logger) *CommentHandler {
	return &CommentHandler{svc: svc, log: log}
}

// RegisterRoutes registers the comment API routes on a protected group.
func (h *CommentHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/tasks/:id/comments", h.list)
	r.Post("/api/v1/tasks/:id/comments", h.create)
}

// CreateCommentRequest is the body of POST /api/v1/tasks/:id/comments.
type CreateCommentRequest struct {
	Body string `json:"body"`
	// Type is note (default), progress, blocker, review, decision, design or system.
	Type string `json:"type"`
}

// CommentResponse wraps one comment.
type CommentResponse struct {
	Data *model.Comment `json:"data"`
}

// CommentListResponse wraps a task's comments in chronological order.
type CommentListResponse struct {
	Data []*model.Comment `json:"data"`
}

func (h *CommentHandler) list(c fiber.Ctx) error {
	comments, err := h.svc.ListByTask(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(CommentListResponse{Data: comments})
}

func (h *CommentHandler) create(c fiber.Ctx) error {
	var req CreateCommentRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	cm, err := h.svc.CreateTyped(c.Context(), c.Params("id"), req.Body, req.Type)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(CommentResponse{Data: cm})
}
