package sessionrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"iamhero.dev/internal/sessionchannel"
	"iamhero.dev/pkg/hubtime"
)

// requestLimit bounds one hub call so a stuck hub cannot hang the relay.
const requestLimit = 10 * time.Second

// Hub is the relay's side of the hub API (the hook token's
// /api/v1/agent-messages endpoints).
type Hub struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
	// Machine is sent as X-Machine, the label the Sessions page shows.
	Machine string

	mu  sync.Mutex
	now time.Time // see Now
}

// Now is the newest time the hub named in an answer, on its own clock: what
// happens from here on is later. Zero: none yet, or an older hub.
func (h *Hub) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *Hub) heard(resp *http.Response) time.Time {
	at := hubtime.Of(resp.Header)
	h.mu.Lock()
	defer h.mu.Unlock()
	if at.After(h.now) {
		h.now = at
	}
	return at
}

// Leased is one message reserved for us.
type Leased struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	TaskKey   string `json:"task_key"`
	// FromSession names the sending session of a direct message; empty
	// means the owner.
	FromSession string `json:"from_session"`
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	// Steer: the sender asked to push the text into a running turn (the
	// hub saw "!steer " on the stored text and cut it). Only Pi uses it.
	Steer bool `json:"steer"`
}

// Result is our outcome for one leased message.
type Result struct {
	ID      string `json:"id"`
	Outcome string `json:"outcome"`
}

// Outcomes, as the hub names them.
const (
	Delivered = "delivered"
	Failed    = "failed"
	Uncertain = "uncertain"
)

// Lease reserves the pending messages of the sessions.
func (h *Hub) Lease(ctx context.Context, runnerID string, sessions []string) ([]Leased, error) {
	var out struct {
		Messages []Leased `json:"messages"`
	}
	err := h.post(ctx, "/api/v1/agent-messages/lease", map[string]any{"runner_id": runnerID, "session_ids": sessions}, http.StatusOK, &out)
	return out.Messages, err
}

// Settle reports the outcomes and returns the ids the hub recorded. It leaves
// out a message whose lease is no longer ours; that one may be handed out again.
func (h *Hub) Settle(ctx context.Context, runnerID string, results []Result) (recorded []string, err error) {
	var out struct {
		Results []struct {
			ID string `json:"id"`
			OK bool   `json:"ok"`
		} `json:"results"`
	}
	if err = h.post(ctx, "/api/v1/agent-messages/settle", map[string]any{"runner_id": runnerID, "results": results}, http.StatusOK, &out); err != nil {
		return nil, err
	}
	for _, r := range out.Results {
		if r.OK {
			recorded = append(recorded, r.ID)
		}
	}
	return recorded, nil
}

// Reply stores a session's answer to the owner.
func (h *Hub) Reply(ctx context.Context, sessionID, text string) error {
	return h.ReplyTo(ctx, sessionID, text, "")
}

// ReplyTo is Reply tied to the message it answers (in_reply_to); an empty
// id sends no such field.
func (h *Hub) ReplyTo(ctx context.Context, sessionID, text, inReplyTo string) error {
	return h.PostReply(ctx, sessionID, text, inReplyTo, "")
}

// PostReply is ReplyTo with a reply_id, the idempotency key: the hub keeps
// one reply per id and session, so posting again after a lost response
// stores nothing new. An empty id sends none. A text too long for the hub is
// cut: one that an earlier runner left in the outbox still is whole.
func (h *Hub) PostReply(ctx context.Context, sessionID, text, inReplyTo, replyID string) error {
	body := map[string]string{"session_id": sessionID, "text": sessionchannel.FitReply(text)}
	if inReplyTo != "" {
		body["in_reply_to"] = inReplyTo
	}
	if replyID != "" {
		body["reply_id"] = replyID
	}
	return h.post(ctx, "/api/v1/agent-messages/reply", body, http.StatusCreated, nil)
}

// Seen marks messages as taken in by the session (for Codex: the turn
// accepted the text).
func (h *Hub) Seen(ctx context.Context, sessionID string, ids []string) error {
	return h.post(ctx, "/api/v1/agent-messages/seen", map[string]any{"session_id": sessionID, "ids": ids}, http.StatusOK, nil)
}

// Event stores a hook-shaped session event, the way the Claude hook does;
// it is how a Codex thread appears on the Sessions page.
func (h *Hub) Event(ctx context.Context, event map[string]any) error {
	return h.post(ctx, "/api/v1/agent-events", event, http.StatusAccepted, nil)
}

// End is Event for a SessionEnd. taken is false when the hub heard of the session
// after the end was proved: it may be open again.
func (h *Hub) End(ctx context.Context, event map[string]any) (taken bool, err error) {
	out := struct {
		Stored bool `json:"stored"`
	}{}
	err = h.post(ctx, "/api/v1/agent-events", event, http.StatusAccepted, &out)
	return out.Stored, err
}

// statusError is a hub answer with an unexpected status; the code tells a
// refusal that will not change (4xx) from an outage worth retrying.
type statusError struct {
	Path string
	Code int
}

func (e *statusError) Error() string { return fmt.Sprintf("post %s: status %d", e.Path, e.Code) }

func (h *Hub) post(ctx context.Context, path string, in any, want int, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	req.Header.Set("Content-Type", "application/json")
	if h.Machine != "" {
		req.Header.Set("X-Machine", h.Machine)
	}
	resp, err := h.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("post %s: %w", path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	h.heard(resp)
	if resp.StatusCode != want {
		return &statusError{Path: path, Code: resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}
