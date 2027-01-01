package sessionrelay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// outboxHub is a hub for the reply endpoint only. Like the real one it
// stores one reply per reply_id; fail(n) decides what the n-th post
// (counted from 1) gets: "" = a normal answer, "503" = an outage before the
// hub stored anything, "lost" = the reply is stored but the connection
// breaks before the response.
type outboxHub struct {
	mu      sync.Mutex
	posts   int
	ids     []string          // reply_id of every post
	stored  map[string]string // reply_id → text (what the hub keeps)
	forward int               // forwards made: once per stored reply
	fail    func(n int) string
	srv     *httptest.Server
}

func newOutboxHub(t *testing.T, fail func(int) string) *outboxHub {
	h := &outboxHub{stored: map[string]string{}, fail: fail}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var in struct {
			Text    string `json:"text"`
			ReplyID string `json:"reply_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.posts++
		h.ids = append(h.ids, in.ReplyID)
		mode := ""
		if h.fail != nil {
			mode = h.fail(h.posts)
		}
		if mode == "503" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if _, dup := h.stored[in.ReplyID]; !dup {
			h.stored[in.ReplyID] = in.Text
			h.forward++
		}
		if mode == "lost" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func outboxRelay(h *outboxHub, path string, t *testing.T) *Relay {
	return &Relay{Hub: &Hub{BaseURL: h.srv.URL, Token: "t", HTTP: h.srv.Client()}, RunnerID: "r1", Logf: testLogf(t), OutboxPath: path}
}

func (h *outboxHub) snapshot() (posts int, ids []string, stored map[string]string, forwards int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := map[string]string{}
	for k, v := range h.stored {
		cp[k] = v
	}
	return h.posts, append([]string(nil), h.ids...), cp, h.forward
}

// The hub stored the reply but the response never came back: the answer
// stays in the outbox, the retry carries the same reply_id, and the hub
// still has one reply and one forward.
func TestOutbox_LostResponseRetriesWithTheSameReplyID(t *testing.T) {
	h := newOutboxHub(t, func(n int) string {
		if n == 1 {
			return "lost"
		}
		return ""
	})
	path := filepath.Join(t.TempDir(), "outbox.jsonl")
	r := outboxRelay(h, path, t)
	require.NoError(t, r.sendReply(context.Background(), "s1", "the answer", "m1"))
	n, _ := OutboxStatus(path, utc.Now())
	assert.Equal(t, 1, n, "kept until the hub's answer is seen")

	r.flushOutbox(context.Background())
	posts, ids, stored, forwards := h.snapshot()
	assert.Equal(t, 2, posts)
	assert.Equal(t, ids[0], ids[1], "same reply_id on the retry")
	assert.Len(t, stored, 1)
	assert.Equal(t, 1, forwards)
	n, _ = OutboxStatus(path, utc.Now())
	assert.Zero(t, n)
}

// A 503 leaves the answer in the outbox; the next pass delivers it.
func TestOutbox_503ThenSuccess(t *testing.T) {
	h := newOutboxHub(t, func(n int) string {
		if n <= 2 {
			return "503"
		}
		return ""
	})
	r := outboxRelay(h, "", t)
	require.NoError(t, r.sendReply(context.Background(), "s1", "text", ""))
	r.flushOutbox(context.Background()) // second 503
	_, _, stored, _ := h.snapshot()
	assert.Empty(t, stored)
	r.flushOutbox(context.Background())
	_, _, stored, _ = h.snapshot()
	assert.Len(t, stored, 1)
	assert.Empty(t, r.box().snapshot())
}

// A refusal that will not change (404, the session is unknown) is dropped,
// not retried for a day.
func TestOutbox_RefusalIsDropped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(srv.Close)
	r := &Relay{Hub: &Hub{BaseURL: srv.URL, Token: "t", HTTP: srv.Client()}, Logf: testLogf(t)}
	require.NoError(t, r.sendReply(context.Background(), "s1", "text", "m1"))
	assert.Empty(t, r.box().snapshot())
}

// The runner restarts with an answer unsent: a new Relay loads the file and
// posts it, and a different request gets a different reply_id.
func TestOutbox_RestartPostsWhatWasLeft(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.jsonl")
	down := newOutboxHub(t, func(int) string { return "503" })
	require.NoError(t, outboxRelay(down, path, t).sendReply(context.Background(), "s1", "first", "m1"))
	require.NoError(t, outboxRelay(down, path, t).sendReply(context.Background(), "s1", "second", "m2"))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	up := newOutboxHub(t, nil)
	r2 := outboxRelay(up, path, t) // the restarted runner
	r2.flushOutbox(context.Background())
	_, ids, stored, forwards := up.snapshot()
	assert.Len(t, stored, 2)
	assert.NotEqual(t, ids[0], ids[1])
	assert.Equal(t, 2, forwards)
	n, _ := OutboxStatus(path, utc.Now())
	assert.Zero(t, n)
}

// An answer that the hub fails to take waits; the ones behind it go out.
func TestOutbox_OneFailingAnswerDoesNotHoldTheOthers(t *testing.T) {
	h := newOutboxHub(t, func(n int) string {
		if n == 1 {
			return "503"
		}
		return ""
	})
	r := outboxRelay(h, "", t)
	for _, id := range []string{"first-01", "second-1"} {
		require.NoError(t, r.box().add(outboxEntry{ReplyID: id, SessionID: "s", Text: id, Created: utc.Now()}))
	}
	r.flushOutbox(context.Background())
	_, _, stored, _ := h.snapshot()
	assert.Equal(t, map[string]string{"second-1": "second-1"}, stored)
	r.flushOutbox(context.Background())
	_, _, stored, _ = h.snapshot()
	assert.Len(t, stored, 2)
}

// The reply id of an answer to a known message is the same on every run, so
// a retry after a restart cannot become a second reply.
func TestOutbox_ReplyIDIsStablePerRequest(t *testing.T) {
	assert.Equal(t, replyIDFor("s1", "m1"), replyIDFor("s1", "m1"))
	assert.NotEqual(t, replyIDFor("s1", "m1"), replyIDFor("s2", "m1"))
	assert.NotEqual(t, replyIDFor("s1", ""), replyIDFor("s1", ""))
	assert.Regexp(t, `^[A-Za-z0-9_-]{8,64}$`, replyIDFor("s1", ""))
}

// Doctor's numbers: count and age of the oldest unsent answer.
func TestOutbox_StatusCountsAndAges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.jsonl")
	n, age := OutboxStatus(path, utc.Now())
	assert.Zero(t, n)
	assert.Zero(t, age)
	now := utc.Now()
	o := loadOutbox(path)
	require.NoError(t, o.add(outboxEntry{ReplyID: "a", SessionID: "s", Text: "x", Created: now.Add(-3 * time.Hour)}))
	require.NoError(t, o.add(outboxEntry{ReplyID: "b", SessionID: "s", Text: "y", Created: now.Add(-time.Minute)}))
	n, age = OutboxStatus(path, now)
	assert.Equal(t, 2, n)
	assert.Equal(t, 3*time.Hour, age)
}

// An answer older than the give-up age is dropped, not posted.
func TestOutbox_OldAnswerIsDropped(t *testing.T) {
	h := newOutboxHub(t, nil)
	r := outboxRelay(h, "", t)
	require.NoError(t, r.box().add(outboxEntry{ReplyID: "old-1234", SessionID: "s", Text: "x", Created: utc.Now().Add(-25 * time.Hour)}))
	r.flushOutbox(context.Background())
	posts, _, _, _ := h.snapshot()
	assert.Zero(t, posts)
	assert.Empty(t, r.box().snapshot())
}

// A turn that streams far more than the notification buffer holds before
// its answer: the final answer still comes back.
func TestCodex_ManyNotificationsDoNotLoseTheFinalAnswer(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.noise = 400 // 800 notes of deltas and tool items, buffer holds 256
	h := newReplyHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "go"}})
	h.seenDelay = 500 * time.Millisecond // the watcher reads nothing meanwhile
	r := relayFor(t, h, sock)
	require.NoError(t, r.Once(context.Background()))
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.replies["m1"] == "done: t1"
	}, 5*time.Second, 20*time.Millisecond)
}
