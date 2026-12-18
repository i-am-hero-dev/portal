package sessionrelay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replyHub is a hub that records which message each reply answers.
type replyHub struct {
	mu      sync.Mutex
	msgs    []Leased
	replies map[string]string // in_reply_to → text
	srv     *httptest.Server
	settled []Result
	// seenDelay slows the read mark, during which the turn's watcher is not
	// yet reading its notifications.
	seenDelay time.Duration
}

func newReplyHub(t *testing.T, msgs []Leased) *replyHub {
	h := &replyHub{msgs: msgs, replies: map[string]string{}}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var in map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.URL.Path {
		case "/api/v1/agent-messages/lease":
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": h.msgs})
			h.msgs = nil
		case "/api/v1/agent-messages/settle":
			var rs []Result
			_ = json.Unmarshal(in["results"], &rs)
			h.settled = append(h.settled, rs...)
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/api/v1/agent-messages/reply":
			var to, text string
			_ = json.Unmarshal(in["in_reply_to"], &to)
			_ = json.Unmarshal(in["text"], &text)
			h.replies[to] = text
			w.WriteHeader(http.StatusCreated)
		case "/api/v1/agent-events":
			w.WriteHeader(http.StatusAccepted)
		case "/api/v1/agent-messages/seen":
			time.Sleep(h.seenDelay)
			_, _ = w.Write([]byte(`{"marked":1}`))
		}
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func relayFor(t *testing.T, h *replyHub, sock string) *Relay {
	t.Helper()
	hub := &fakeHub{srv: h.srv}
	r := codexRelay(t, hub, sock, true)
	return r
}

// Two messages steered into one running turn each get their own reply,
// tied to the id of the message it answers.
func TestCodex_TwoMessagesInOneTurnEachGetTheirReply(t *testing.T) {
	_, sock := newFakeCodex(t, map[string]string{"t-busy": "active"})
	h := newReplyHub(t, []Leased{
		{ID: "m1", SessionID: "codex-t-busy", Text: "one"},
		{ID: "m2", SessionID: "codex-t-busy", Text: "two"},
	})
	r := relayFor(t, h, sock)
	require.NoError(t, r.Once(context.Background()))
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.replies) == 2
	}, 3*time.Second, 20*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	assert.Equal(t, map[string]string{"m1": "done: t-busy", "m2": "done: t-busy"}, h.replies)
	assert.ElementsMatch(t, []Result{{"m1", Delivered}, {"m2", Delivered}}, h.settled)
}

// A thread/read that fails before turn/start was written means the message
// was not sent: failed (retryable), not uncertain.
func TestCodex_ReadFailureBeforeSendIsFailed(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.refuse["thread/read"] = true
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "x"}})
	r := codexRelay(t, hub, sock, true)
	// Offer the thread directly: with thread/read refused it would not be listed.
	got := r.Codex.deliver(context.Background(), r, Leased{ID: "m1", SessionID: "codex-t1", Text: "x"})
	assert.Equal(t, Failed, got)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	for _, c := range fc.calls {
		assert.NotContains(t, c, "turn/start")
	}
}

// No answer to turn/start (the request was written) stays uncertain.
func TestCodex_NoAnswerAfterWriteIsUncertain(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.hang["turn/start"] = true
	hub := newFakeHub(t, nil)
	r := codexRelay(t, hub, sock, true)
	old := callTimeout
	callTimeout = 300 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	got := r.Codex.deliver(context.Background(), r, Leased{ID: "m1", SessionID: "codex-t1", Text: "x"})
	assert.Equal(t, Uncertain, got)
}

// The preview of a thread is never published; without a name the folder
// is shown. Cwds limits which threads are relayed.
func TestCodex_NameIsNeverThePreviewAndCwdsLimit(t *testing.T) {
	_, sock := newFakeCodex(t, map[string]string{"t1": "idle", "t2": "idle"})
	hub := newFakeHub(t, nil)
	r := codexRelay(t, hub, sock, true)
	ts := r.Codex.threads(context.Background())
	require.Len(t, ts, 2)
	for _, th := range ts {
		assert.NotContains(t, th.Name, "secret preview")
	}
	r.Codex.Cwds = []string{"/w/t1"}
	ts = r.Codex.threads(context.Background())
	require.Len(t, ts, 1)
	assert.Equal(t, "t1", ts[0].ID)
}
