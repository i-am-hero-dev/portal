package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// The two kinds the comment form can send (its Comment / Command switch).
const (
	commentKindComment = "comment"
	commentKindCommand = "command"
)

// WithCommands lets the comment form send commands to the task's session.
func WithCommands(s task.CommandSender) CommentOption {
	return func(h *CommentHandler) { h.commands = s }
}

// sendCommand sends the text to the task's session first and stores the
// "command" comment only after that worked. A command nobody can receive
// fails here (409, shown above the form) with nothing queued and nothing
// stored, and htmx keeps the textarea as it was, so the owner's text is not
// lost and can be sent as a plain comment instead.
//
// The comment is stored without notice: the session already has the command
// as a direct message, a second copy as a "comment" would be noise.
func (h *CommentHandler) sendCommand(c fiber.Ctx, taskID, body string) error {
	if h.commands == nil {
		return errx.Validation("commands are not available on this server")
	}
	if _, err := h.commands.SendCommand(c.Context(), taskID, body); err != nil {
		return err
	}
	_, err := h.commentSvc.CreateTyped(task.WithoutNotice(c.Context()), taskID, body, model.CommentCommand)
	return err
}
