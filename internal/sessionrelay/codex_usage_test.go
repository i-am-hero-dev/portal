package sessionrelay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/codexrollout"
	"iamhero.dev/pkg/utc"
)

// usageHub records the usage uploads and answers them with status.
type usageHub struct {
	mu     sync.Mutex
	bodies []string
	status int
}

func (h *usageHub) start(t *testing.T) *Hub {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		if r.URL.Path == "/api/v1/agent-sessions/transcript" {
			h.bodies = append(h.bodies, string(raw))
		}
		w.WriteHeader(h.status)
	}))
	t.Cleanup(srv.Close)
	return &Hub{BaseURL: srv.URL, Token: "t", HTTP: srv.Client()}
}

func (h *usageHub) answer(status int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status = status
}

func (h *usageHub) got() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.bodies...)
}

// rollout appends n requests to the thread's file under home.
func rollout(t *testing.T, home, thread string, from, n int) {
	t.Helper()
	dir := filepath.Join(home, ".codex", "sessions", "2026", "12", "01")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	var b strings.Builder
	if from == 0 {
		fmt.Fprintf(&b, `{"type":"session_meta","payload":{"id":%q,"session_id":%q}}`+"\n", thread, thread)
		b.WriteString(`{"type":"response_item","payload":{"text":"private words"}}` + "\n")
	}
	for i := from; i < from+n; i++ {
		fmt.Fprintf(&b, `{"timestamp":"2026-12-01T10:00:%02dZ","type":"token_usage_record","payload":{"response_id":"r%d","model":"gpt-a","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":2,"total_tokens":12}}}`+"\n", i, i)
	}
	fd, err := os.OpenFile(filepath.Join(dir, "rollout-x-"+thread+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = fd.WriteString(b.String())
	require.NoError(t, err)
	require.NoError(t, fd.Close())
}

func TestCodexUsage_SendsTheWholeSessionWhenItGrew(t *testing.T) {
	home, h := t.TempDir(), &usageHub{status: http.StatusAccepted}
	r := &Relay{Hub: h.start(t), Logf: t.Logf}
	u, now := newCodexUsage(home), utc.Now()
	open := []CodexThread{{ID: "t1", SessionID: "codex-t1", Cwd: "/w/x", Branch: "main"}}
	// step runs one due round with the given open threads and waits for it.
	step := func(ts []CodexThread) {
		t.Helper()
		now = now.Add(usageEvery)
		u.follow(context.Background(), r, ts, now)
		require.Eventually(t, func() bool { u.mu.Lock(); defer u.mu.Unlock(); return !u.running }, 5*time.Second, time.Millisecond)
	}

	step(open)
	assert.Empty(t, h.got(), "no request yet: nothing to send")

	rollout(t, home, "t1", 0, 2)
	rollout(t, home, "not-served", 0, 2)
	step(open)
	step(open)
	require.Len(t, h.got(), 1, "sent once, and only the served thread")
	assert.True(t, strings.HasPrefix(h.got()[0], `{"session_id":"codex-t1","usage_only":true,`), "the hub reads these two first")
	assert.NotContains(t, h.got()[0], "private")
	var body struct {
		Usage   []codexrollout.Entry `json:"usage"`
		Dropped *int                 `json:"usage_dropped"`
	}
	require.NoError(t, json.Unmarshal([]byte(h.got()[0]), &body))
	assert.Equal(t, codexrollout.Entry{At: "2026-12-01T10:00:00Z", Model: "gpt-a", In: 6, Out: 2, CacheRead: 4}, body.Usage[0])
	require.NotNil(t, body.Dropped)
	assert.Zero(t, *body.Dropped)

	// An outage is retried, a refusal is not.
	h.answer(http.StatusBadGateway)
	rollout(t, home, "t1", 2, 1)
	step(open)
	step(open)
	assert.Len(t, h.got(), 3)
	h.answer(http.StatusUnprocessableEntity)
	step(open)
	step(open)
	assert.Len(t, h.got(), 4)

	// Closed: its last requests are still sent, then it is forgotten.
	h.answer(http.StatusAccepted)
	rollout(t, home, "t1", 3, 1)
	step(nil)
	require.Len(t, h.got(), 5)
	assert.Equal(t, 4, strings.Count(h.got()[4], `"at"`), "every upload is the whole session")
	assert.Empty(t, u.threads)

	// Not due: no round.
	u.follow(context.Background(), r, open, now.Add(time.Second))
	assert.Empty(t, u.threads)
}

func TestCodexUsage_SendsTheNewestUpToTheCap(t *testing.T) {
	h := &usageHub{status: http.StatusAccepted}
	usage := make([]codexrollout.Entry, maxUsageEntries+3)
	usage[3].Model = "first-kept"
	require.NoError(t, h.start(t).CodexUsage(context.Background(), &CodexThread{SessionID: "codex-t1"}, usage))
	body := h.got()[0]
	assert.Contains(t, body, `"usage_dropped":3`)
	assert.Contains(t, body, `"usage":[{"at":"","model":"first-kept"`)
}

// The relay's own loop starts the rounds: a thread open in the daemon.
func TestCodexUsage_RunsFromTheRelayLoop(t *testing.T) {
	home, h := t.TempDir(), &usageHub{status: http.StatusAccepted}
	_, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	rollout(t, home, "t1", 0, 1)
	r := codexRelay(t, &fakeHub{srv: httptest.NewServer(http.NotFoundHandler())}, sock, true)
	r.Hub = h.start(t)
	r.Codex.usage = newCodexUsage(home)
	r.codexThreads(context.Background())
	require.Eventually(t, func() bool { return len(h.got()) == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.Contains(t, h.got()[0], `"codex-t1"`)
}
