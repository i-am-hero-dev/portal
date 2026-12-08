// Package handlers exposes the hook channel of the agent inbox (HERO-93):
// the Claude Code hook script asks for its session's pending messages and
// prints them as additional context for the model.
package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
)

// Sessions finds the task a hooked session is bound to (claim_task).
type Sessions interface {
	FindSession(ctx context.Context, sessionID string) (*eventmodel.Session, error)
}

// Inbox is what the hook channel needs from the agent inbox.
type Inbox interface {
	ForHook(ctx context.Context, taskID bson.ObjectID) ([]agentmsg.Message, error)
}

// Handler serves GET /api/v1/agent-messages.
type Handler struct {
	sessions Sessions
	inbox    Inbox
}

// New creates the handler.
func New(sessions Sessions, inbox Inbox) *Handler { return &Handler{sessions: sessions, inbox: inbox} }

// RegisterRoutes registers the endpoint on the protected group (Bearer
// token of the hook, like /api/v1/agent-events).
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/agent-messages", h.pending)
}

// PendingResponse is what the hook script reads. Context is ready to hand
// to the model; empty means "nothing to say" and the script prints nothing.
type PendingResponse struct {
	Count   int    `json:"count"`
	Context string `json:"context,omitempty"`
}

func (h *Handler) pending(c fiber.Ctx) error {
	sid := strings.TrimSpace(c.Query("session_id"))
	if sid == "" || len(sid) > 200 {
		return errx.Validation("session_id is required")
	}
	sess, err := h.sessions.FindSession(c.Context(), sid)
	if errors.Is(err, agentevent.ErrSessionNotFound) || (err == nil && !sess.Bound()) {
		return c.JSON(PendingResponse{})
	}
	if err != nil {
		return err
	}
	msgs, err := h.inbox.ForHook(c.Context(), *sess.TaskID)
	if err != nil {
		var xe *errx.Error
		if errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
			return c.JSON(PendingResponse{}) // task outside the token's areas
		}
		return err
	}
	return c.JSON(PendingResponse{Count: len(msgs), Context: contextText(msgs)})
}

// contextText is the block the model sees. It says where it comes from, so
// the agent does not mistake it for the person typing in the session.
func contextText(msgs []agentmsg.Message) string {
	if len(msgs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Messages from iamhero about the task you hold (written on the task page, not typed here):\n")
	for i := range msgs {
		b.WriteString("- ")
		b.WriteString(msgs[i].Line())
		b.WriteString("\n")
	}
	return b.String()
}
