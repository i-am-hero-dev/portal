package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
)

// ReplyRequest is a session's answer to the owner, sent by the session's
// channel process when the session answered with SendMessage on its socket
// (the same thing reply_to_owner does over MCP).
type ReplyRequest struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	// InReplyTo is the id of the message answered, when the relay knows it
	// (Codex, Pi): a session's answer then goes back to exactly that sender.
	InReplyTo string `json:"in_reply_to,omitempty"`
	// ReplyID is an optional idempotency key made by the relay: a repeated
	// post with the same key returns the stored reply and stores nothing.
	ReplyID string `json:"reply_id,omitempty"`
}

// ReplyResponse confirms the stored reply.
type ReplyResponse struct {
	MessageID string `json:"message_id"`
}

// reply serves POST /api/v1/agent-messages/reply. The token middleware
// requires tasks:write for a POST and refuses run tokens here, so an auto
// run's agent cannot post replies in the owner's name.
func (h *Handler) reply(c fiber.Ctx) error {
	var in ReplyRequest
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation("body must be JSON {session_id, text}")
	}
	m, err := h.inbox.ReplyAndForwardOnce(c.Context(), in.SessionID, in.Text, in.InReplyTo, in.ReplyID)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(ReplyResponse{MessageID: m.ID.Hex()})
}
