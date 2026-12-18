package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	apitokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Runner is what the runner endpoints need from the inbox.
type Runner interface {
	LeaseForSessions(ctx context.Context, runnerID, machine string, sessionIDs []string, ttl time.Duration) ([]service.Leased, error)
	Settle(ctx context.Context, runnerID string, ids, outcomes []string) ([]service.SettleResult, error)
	MarkSeen(ctx context.Context, sessionID string, ids []string) (int, error)
}

// SeenRequest is the hook's read confirmation: the ids it found in the
// session's transcript.
type SeenRequest struct {
	SessionID string   `json:"session_id"`
	IDs       []string `json:"ids"`
}

// SeenResponse says how many messages were newly marked as read.
type SeenResponse struct {
	Marked int `json:"marked"`
}

// LeaseRequest asks for the pending messages of the sessions a runner serves.
type LeaseRequest struct {
	RunnerID     string   `json:"runner_id"`
	SessionIDs   []string `json:"session_ids"`
	LeaseSeconds int      `json:"lease_seconds,omitempty"`
}

// LeasedMessage is one reserved message. Text is the line the session
// should see; ID goes back in the settle request.
type LeasedMessage struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	TaskKey   string `json:"task_key,omitempty"`
	// FromSession is the session that sent a direct message; empty when the
	// owner (or a task comment) is the sender. A runner uses it to keep two
	// senders' messages out of one agent turn.
	FromSession string `json:"from_session,omitempty"`
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	// Steer is set when the sender wrote "!steer " in front of a direct
	// message: the runner may push it into a running turn instead of
	// queueing it. Text already has the prefix cut off. The decision is
	// taken here, on the stored text, because Text is the formatted line
	// ("<name> says: ...") in which the prefix is no longer at the start.
	Steer bool `json:"steer,omitempty"`
}


// LeaseResponse lists the reserved messages, oldest first per session.
type LeaseResponse struct {
	Messages []LeasedMessage `json:"messages"`
}

// SettleItem is the runner's outcome for one message.
type SettleItem struct {
	ID      string `json:"id"`
	Outcome string `json:"outcome"`
}

// SettleRequest reports outcomes for leased messages.
type SettleRequest struct {
	RunnerID string       `json:"runner_id"`
	Results  []SettleItem `json:"results"`
}

// SettleItemResult says whether the outcome was applied.
type SettleItemResult struct {
	ID string `json:"id"`
	OK bool   `json:"ok"`
}

// SettleResponse answers a settle request, item by item.
type SettleResponse struct {
	Results []SettleItemResult `json:"results"`
}

// WithRunner enables POST /api/v1/agent-messages/lease and /settle.
func (h *Handler) WithRunner(r Runner) *Handler {
	h.runner = r
	return h
}

// refuseRunToken: an auto run's agent token must not drain or settle the
// owner's messages for other sessions.
func refuseRunToken(ctx context.Context) error {
	if tok := apitokenhandlers.TokenFromContext(ctx); tok != nil && tok.IsRun() {
		return errx.Forbidden("a run token cannot lease agent messages")
	}
	return nil
}

// runnerMachine is the runner's X-Machine label, trimmed and cut to the
// length the hook labels have, so it compares with the stored session's.
func runnerMachine(c fiber.Ctx) string {
	m := strings.TrimSpace(c.Get("X-Machine"))
	if r := []rune(m); len(r) > eventmodel.MaxMachineLen {
		m = string(r[:eventmodel.MaxMachineLen])
	}
	return m
}

func (h *Handler) lease(c fiber.Ctx) error {
	if err := refuseRunToken(c.Context()); err != nil {
		return err
	}
	var in LeaseRequest
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation("body must be JSON {runner_id, session_ids}")
	}
	leased, err := h.runner.LeaseForSessions(c.Context(), in.RunnerID, runnerMachine(c), in.SessionIDs, time.Duration(in.LeaseSeconds)*time.Second)
	if err != nil {
		return err
	}
	// The runner's poll is the channel heartbeat of every session it
	// serves, as the per-session channel poll was: the Sessions page
	// offers sending only to sessions with a live channel.
	now := utc.Now()
	for _, sid := range in.SessionIDs {
		// The service skipped blank and oversized ids; touching one would
		// upsert a junk session row.
		if sid = strings.TrimSpace(sid); sid == "" || len(sid) > 200 {
			continue
		}
		// The runner lists every live session of its machine; only those
		// the hook already registered get the heartbeat, so an unknown id
		// never becomes a session row.
		if _, err := h.sessions.FindSession(c.Context(), sid); errors.Is(err, agentevent.ErrSessionNotFound) {
			continue
		} else if err != nil {
			return err
		}
		if err := h.sessions.TouchChannel(c.Context(), sid, now); err != nil {
			return err
		}
	}
	out := LeaseResponse{Messages: make([]LeasedMessage, 0, len(leased))}
	for i := range leased {
		m := leased[i].Message // a copy: the prefix is cut from it, not from the stored text
		// Only a direct message can steer; a task comment starting with
		// "!steer " is plain text. A session-to-session message has the
		// request stored apart (its text starts with a header); the owner's
		// message still carries the prefix in its text.
		steer := m.Kind == agentmsg.KindDirect && m.Steer
		if rest, ok := strings.CutPrefix(m.Text, service.SteerPrefix); ok && m.Kind == agentmsg.KindDirect {
			m.Text, steer = rest, true
		}
		out.Messages = append(out.Messages, LeasedMessage{
			ID: m.ID.Hex(), SessionID: leased[i].SessionID, TaskKey: m.TaskKey, FromSession: m.FromSession, Kind: m.Kind, Text: m.Line(), Steer: steer,
		})
	}
	return c.JSON(out)
}

func (h *Handler) settle(c fiber.Ctx) error {
	if err := refuseRunToken(c.Context()); err != nil {
		return err
	}
	var in SettleRequest
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation("body must be JSON {runner_id, results}")
	}
	ids := make([]string, len(in.Results))
	outcomes := make([]string, len(in.Results))
	for i, r := range in.Results {
		ids[i], outcomes[i] = r.ID, r.Outcome
	}
	res, err := h.runner.Settle(c.Context(), in.RunnerID, ids, outcomes)
	if err != nil {
		return err
	}
	out := SettleResponse{Results: make([]SettleItemResult, len(res))}
	for i, r := range res {
		out.Results[i] = SettleItemResult{ID: r.ID, OK: r.OK}
	}
	return c.JSON(out)
}

// seen serves POST /api/v1/agent-messages/seen for the session's hook.
func (h *Handler) seen(c fiber.Ctx) error {
	if err := refuseRunToken(c.Context()); err != nil {
		return err
	}
	var in SeenRequest
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation("body must be JSON {session_id, ids}")
	}
	n, err := h.runner.MarkSeen(c.Context(), in.SessionID, in.IDs)
	if err != nil {
		return err
	}
	return c.JSON(SeenResponse{Marked: n})
}
