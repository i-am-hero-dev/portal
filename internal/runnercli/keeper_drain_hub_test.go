package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/codex"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// eventHub stores the events it confirms, once each, and answers the rest. It works inside
// a synctest bubble.
type eventHub struct {
	mu     sync.Mutex
	stored []int64
	calls  map[string]int // by the last element of the path
	// events decides the answer to a post of events: a status, 0 = take them.
	events func(ctx context.Context) int
	reply  func(path string, body []byte) any
}

func (h *eventHub) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	code, reply := http.StatusOK, any(proto.ReportReply{State: model.RunRunning})
	h.mu.Lock()
	if h.calls == nil {
		h.calls = map[string]int{}
	}
	h.calls[name]++
	events, answer := h.events, h.reply
	h.mu.Unlock()
	switch {
	case name == "events":
		var b proto.SessionBatch
		if err = json.Unmarshal(body, &b); err != nil {
			return nil, err
		}
		if events != nil {
			code = events(r.Context())
		}
		if err = r.Context().Err(); err != nil {
			return nil, err
		}
		if code == 0 || code == http.StatusOK || code == http.StatusBadGateway { // a 502 lost the answer
			h.store(b.Events)
			reply = proto.SessionAck{Confirmed: b.LastSeq}
		}
		if code == 0 {
			code = http.StatusOK
		}
	case answer != nil:
		reply = answer(r.URL.Path, body)
	}
	out, err := json.Marshal(reply)
	header := http.Header{}
	if code == http.StatusConflict {
		header.Set(proto.LeaseHeader, "stale")
	}
	return &http.Response{StatusCode: code, Header: header, Body: io.NopCloser(strings.NewReader(string(out))), Request: r}, err
}

func (h *eventHub) store(events []agent.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range events {
		if !slices.Contains(h.stored, events[i].Seq) {
			h.stored = append(h.stored, events[i].Seq)
		}
	}
}

func (h *eventHub) seen() []int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.stored)
}

// eventPool is a pool on an eventHub whose followers end with stop.
func eventPool(t *testing.T, hub *eventHub) (p *keeperPool, stop func()) {
	t.Helper()
	c := NewClient("http://hub.test", "paired")
	c.http.Transport = hub
	ctx, cancel := context.WithCancel(t.Context())
	p = &keeperPool{hub: c, log: zaptest.NewLogger(t), data: t.TempDir(), host: &host.Host{}, ctx: ctx}
	require.NoError(t, os.MkdirAll(keeperBase(p.data, limitedRun), 0o700))
	return p, func() {
		cancel()
		p.wg.Wait()
	}
}

// codexFollowed is a real Codex session without its app-server: it has a log to append to.
func codexFollowed(t *testing.T, passes *reviewPasses) (*followed, *agent.EventLog) {
	t.Helper()
	s, err := codex.Open(codex.Config{ID: "session", Socket: "/tmp/none.sock", Cwd: t.TempDir()})
	require.NoError(t, err)
	f := &followed{run: limitedRun, id: "session", epoch: 7, next: 1, stay: true,
		s: &hostedCodex{Session: s, sessions: t.TempDir(), passes: passes}}
	return f, s.Log()
}

func now() time.Time { return utc.Now() }
