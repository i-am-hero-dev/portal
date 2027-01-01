// Package handlers exposes the hook channel of the agent inbox (HERO-93):
// the Claude Code hook script asks for its session's pending messages and
// prints them as additional context for the model.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Sessions finds the task a hooked session is bound to (claim_task).
type Sessions interface {
	FindSession(ctx context.Context, sessionID string) (*eventmodel.Session, error)
	// TouchChannels refreshes existing sessions without registering unknown IDs.
	TouchChannels(context.Context, []string, time.Time) error
	// TouchChannel records that the session's channel process polled.
	TouchChannel(ctx context.Context, sessionID string, at time.Time) error
}

// Inbox is what the hook channel needs from the agent inbox.
type Inbox interface {
	ForHook(ctx context.Context, taskID bson.ObjectID) ([]agentmsg.Message, error)
	// ForSession hands over and acks the session's direct messages.
	ForSession(ctx context.Context, sessionID, via string) ([]agentmsg.Message, error)
	// ReplyAndForwardOnce stores a session's answer to the owner, and queues
	// it for the session that wrote last when that was another session; the
	// same non-empty replyID returns the stored answer and does only what
	// is missing. An error means the caller should try again.
	ReplyAndForwardOnce(ctx context.Context, sessionID, text, inReplyTo, replyID string) (*agentmsg.Message, error)
}

// Delivery channels recorded on the messages this endpoint hands over.
// viaHook: the hook script pulls on the session's next step. viaChannel:
// the session's channel process (`iamhero channel`) polls every few
// seconds and pushes into the session, waking it when idle. Both read the
// same queue and the queue acks what it returns, so a message reaches the
// session through exactly one of them.
const (
	viaHook    = "hook"
	viaChannel = "channel"
)

// Handler serves GET /api/v1/agent-messages.
type Handler struct {
	sessions Sessions
	inbox    Inbox
	// runs: optional, see WithRuns.
	runs RunSessions
	// runner: optional, see WithRunner.
	runner Runner
}

// New creates the handler.
func New(sessions Sessions, inbox Inbox) *Handler { return &Handler{sessions: sessions, inbox: inbox} }

// RegisterRoutes registers the endpoint on the protected group (Bearer
// token of the hook, like /api/v1/agent-events).
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/agent-messages", h.pending)
	r.Post("/api/v1/agent-messages/reply", h.reply)
	if h.runner != nil {
		r.Post("/api/v1/agent-messages/lease", h.lease)
		r.Post("/api/v1/agent-messages/settle", h.settle)
		r.Post("/api/v1/agent-messages/seen", h.seen)
	}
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
	via := c.Query("via", viaHook)
	if via != viaHook && via != viaChannel {
		return errx.Validation("via must be hook or channel")
	}
	if err := h.checkRunToken(c.Context(), sid); err != nil {
		return err
	}
	if via == viaChannel {
		// The poll itself is the channel's heartbeat: /sessions shows the
		// session as "push" while it keeps coming.
		if err := h.sessions.TouchChannel(c.Context(), sid, utc.Now()); err != nil {
			return err
		}
	}
	// Direct messages are addressed to the session itself, so they are
	// delivered whether or not the session holds a task.
	direct, err := h.inbox.ForSession(c.Context(), sid, via)
	if err != nil {
		return err
	}
	task, err := h.taskMessages(c.Context(), sid)
	if err != nil {
		return err
	}
	msgs := make([]agentmsg.Message, 0, len(direct)+len(task))
	msgs = append(append(msgs, direct...), task...)
	return c.JSON(PendingResponse{Count: len(msgs), Context: contextText(msgs, sid)})
}

// taskMessages returns the messages of the task the session is bound to;
// none for an unknown or unbound session, or a task outside the token's
// areas.
func (h *Handler) taskMessages(ctx context.Context, sid string) ([]agentmsg.Message, error) {
	sess, err := h.sessions.FindSession(ctx, sid)
	if errors.Is(err, agentevent.ErrSessionNotFound) || (err == nil && !sess.Bound()) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	msgs, err := h.inbox.ForHook(ctx, *sess.TaskID)
	if err != nil {
		var xe *errx.Error
		if errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
			return nil, nil
		}
		return nil, err
	}
	return msgs, nil
}

// contextText is the block the model sees. It says where it comes from, so
// the agent does not mistake it for the person typing in the session.
// When a direct message is among them, it also says how to answer: the
// owner reads replies on the sessions page, not in this terminal.
func contextText(msgs []agentmsg.Message, sid string) string {
	if len(msgs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Messages from iamhero for this session (written in iamhero by the owner or on the task you hold, not typed here):\n")
	direct := false
	for i := range msgs {
		b.WriteString("- ")
		b.WriteString(msgs[i].Line())
		b.WriteString("\n")
		direct = direct || msgs[i].Kind == agentmsg.KindDirect
	}
	if direct {
		// json.Marshal quotes the id, whatever the caller put in the query.
		// Marshalling two strings cannot fail; if it ever did, the hint is
		// left out and the messages still go through.
		if args, err := json.Marshal(struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}{sid, "..."}); err == nil {
			b.WriteString("To answer the owner, call the iamhero MCP tool reply_to_owner " + string(args) + "; the owner reads it on the iamhero Sessions page.\n")
		}
	}
	return b.String()
}
