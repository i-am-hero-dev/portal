package runnercli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// faultyHub stores what it confirms. It refuses the second request for its number and
// loses the answer of the third.
type faultyHub struct {
	mu       sync.Mutex
	requests int
	stored   []int64
	failed   error // the last answer that could not be written
}

func (h *faultyHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var reply any = proto.ReportReply{State: model.RunRunning}
	switch r.URL.Path {
	case pathOf(proto.PathSessionEventsFmt):
		var b proto.SessionBatch
		if json.NewDecoder(r.Body).Decode(&b) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h.requests++
		if h.requests == 2 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		for _, e := range b.Events {
			if !slices.Contains(h.stored, e.Seq) {
				h.stored = append(h.stored, e.Seq)
			}
		}
		if h.requests == 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		reply = proto.SessionAck{Confirmed: b.LastSeq}
	case pathOf(proto.PathReportFmt):
	default:
		reply = proto.CommandReply{}
	}
	if err := json.NewEncoder(w).Encode(reply); err != nil {
		h.failed = err
	}
}

func (h *faultyHub) seen() (int, []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.requests, slices.Clone(h.stored)
}

func followTalking(t *testing.T, hub *faultyHub) (*talkingSession, func()) {
	t.Helper()
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	p := &keeperPool{beat: 50 * time.Millisecond}
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "fixture"), &Config{DataDir: t.TempDir(), KeeperSessions: true, MaxRuns: 1}, zap.NewNop(), p)
	t.Cleanup(shutdown)
	s := &talkingSession{events: make(chan agent.Event, 512)}
	p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
	return s, shutdown
}

// A busy session with a refusal and a lost answer on the way: few requests, every event
// stored once and in order, and the request for approval at its end is not left waiting.
func TestFollow_BatchesThroughARefusalAndALostAnswer(t *testing.T) {
	t.Parallel()
	hub := &faultyHub{}
	s, _ := followTalking(t, hub)
	kinds := []agent.EventKind{agent.EventText, agent.EventToolUse, agent.EventToolResult}
	for seq := int64(1); seq < 300; seq++ {
		s.events <- agent.Event{Seq: seq, Kind: kinds[seq%3]}
	}
	s.events <- agent.Event{Seq: 300, Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1", Tool: "Bash"}}
	require.Eventually(t, func() bool { _, stored := hub.seen(); return len(stored) == 300 }, 5*time.Second, 10*time.Millisecond)
	requests, stored := hub.seen()
	assert.True(t, slices.IsSorted(stored))
	assert.LessOrEqual(t, requests, 8)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	assert.NoError(t, hub.failed)
}
