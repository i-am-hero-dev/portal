// Package view provides task Templ page rendering handlers.
// This file handles comment-related HTMX endpoints.
package view

import (
	"go.uber.org/zap"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/markdown"
)

// CommentHandler renders comment-related HTMX partials.
type CommentHandler struct {
	commentSvc task.CommentService
	taskSvc    task.Service
	log        *zap.Logger
	// events feeds liveness and the hook-event feed; nil disables both.
	events agentevent.Reader
	// transcripts feeds the Sessions tab; nil hides it.
	transcripts agentevent.TranscriptReader
	// commands delivers the form's "Command" kind to the task's session; nil
	// refuses commands with a message.
	commands task.CommandSender
	// deliveries feeds the delivery evidence of the report card (HERO-254); nil hides it.
	deliveries DeliveryReader
}

// NewCommentHandler creates a new comment view handler.
func NewCommentHandler(commentSvc task.CommentService, taskSvc task.Service, log *zap.Logger, opts ...CommentOption) *CommentHandler {
	h := &CommentHandler{commentSvc: commentSvc, taskSvc: taskSvc, log: log}
	for _, o := range opts {
		o(h)
	}
	return h
}

// RegisterRoutes registers comment view routes on a protected group.
func (h *CommentHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/tab/comments", h.tabComments)
	r.Post("/tasks/:id/comments", h.createComment)
	r.Delete("/tasks/:id/comments/:commentID", h.deleteComment)
	r.Get("/tasks/:id/sheet", h.sheet)
	r.Get("/tasks/:id/report", h.report)
	r.Get("/tasks/:id/live", h.live)
	r.Get("/tasks/:id/sessions/:sid/turns", h.sessionTurns)
	r.Post("/tasks/:id/sheet/release", h.release)
}

// tabComments returns the full comments tab content (comment list + form).
func (h *CommentHandler) tabComments(c fiber.Ctx) error {
	taskID := c.Params("id")
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}

	comments, err := h.commentSvc.ListByTask(c.Context(), taskID)
	if err != nil {
		return err
	}

	items := views.FromCommentModels(comments)
	h.renderMarkdown(items)

	// Render tabs with comments active.
	taskItem := views.FromModel(t)
	return renderTempl(c, views.TaskTabsSectionWithComments(taskItem, "comments", items))
}

// createComment creates a comment (or sends a command, see sendCommand) and
// returns the updated comment list.
func (h *CommentHandler) createComment(c fiber.Ctx) error {
	taskID := c.Params("id")
	body := c.FormValue("body")

	switch kind := c.FormValue("kind"); kind {
	case "", commentKindComment:
		if _, err := h.commentSvc.Create(c.Context(), taskID, body); err != nil {
			return err
		}
	case commentKindCommand:
		if err := h.sendCommand(c, taskID, body); err != nil {
			return err
		}
	default:
		return errx.Validation("kind must be comment or command")
	}

	// The side sheet and report card listen for this and refresh.
	c.Set("HX-Trigger", "task-changed")
	return h.renderCommentList(c, taskID)
}

// deleteComment soft-deletes a comment and returns the updated comment list.
func (h *CommentHandler) deleteComment(c fiber.Ctx) error {
	commentID := c.Params("commentID")
	taskID := c.Params("id")

	if err := h.commentSvc.Delete(c.Context(), commentID); err != nil {
		return err
	}

	// The side sheet and report card listen for this and refresh.
	c.Set("HX-Trigger", "task-changed")
	return h.renderCommentList(c, taskID)
}

// renderCommentList fetches and renders the comment list for a task.
func (h *CommentHandler) renderCommentList(c fiber.Ctx, taskID string) error {
	comments, err := h.commentSvc.ListByTask(c.Context(), taskID)
	if err != nil {
		return err
	}

	items := views.FromCommentModels(comments)
	h.renderMarkdown(items)

	return renderTempl(c, views.CommentList(items, taskID))
}

// renderMarkdown converts markdown bodies to HTML for all comment items.
func (h *CommentHandler) renderMarkdown(items []views.CommentItem) {
	for i := range items {
		html, err := markdown.RenderToHTML(items[i].Body)
		if err != nil {
			h.log.Debug("markdown render failed", zap.Error(err))
			continue
		}
		items[i].BodyHTML = string(html)
	}
}
