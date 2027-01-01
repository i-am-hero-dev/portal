package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// talkingSession tells what is in events and goes on working.
type talkingSession struct {
	agent.Session
	events   chan agent.Event
	detached atomic.Bool
	log      *agent.EventLog
}

func (s *talkingSession) Log() *agent.EventLog { return s.log }

func (s *talkingSession) Events(context.Context, int64) (<-chan agent.Event, error) {
	return s.events, nil
}
func (*talkingSession) Pending() []agent.Approval      { return nil }
func (s *talkingSession) Detach(context.Context) error { s.detached.Store(true); return nil }

// limitedHub refuses the second event of a session until free, and counts the beats.
type limitedHub struct {
	mu      sync.Mutex
	events  []int64 // the number of each event that came, also of a refused one
	refused time.Time
	again   time.Duration // from the refusal to the next event
	beats   int
	missed  int // beats until that event
}

func (h *limitedHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var reply any = proto.ReportReply{State: model.RunRunning}
	switch {
	case r.Header.Get(proto.LeaseHeader) != "7":
		w.WriteHeader(http.StatusTeapot)
	case pathOf(proto.PathReportFmt) == r.URL.Path:
		h.beats++
	case pathOf(proto.PathSessionEventsFmt) == r.URL.Path:
		var batch proto.SessionBatch
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h.events = append(h.events, batch.LastSeq)
		if batch.LastSeq == 2 && h.refused.IsZero() {
			h.refused, h.beats = utc.Now(), 0
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if batch.LastSeq == 2 {
			h.again, h.missed = utc.Now().Sub(h.refused), h.beats
		}
		reply = proto.SessionAck{Confirmed: batch.LastSeq}
	default:
		reply = proto.CommandReply{}
	}
	_ = json.NewEncoder(w).Encode(reply)
}

const limitedRun = "0123456789abcdef01234567"

func pathOf(format string) string { return fmt.Sprintf(format, limitedRun) }

func TestFollow_ARateLimitKeepsTheSession(t *testing.T) {
	t.Parallel()
	hub := &limitedHub{}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	p := &keeperPool{beat: 50 * time.Millisecond}
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "fixture"), &Config{DataDir: t.TempDir(), KeeperSessions: true, MaxRuns: 1}, zap.NewNop(), p)
	t.Cleanup(shutdown)
	s := &talkingSession{events: make(chan agent.Event, 3)}
	for seq := range int64(3) {
		s.events <- agent.Event{Seq: seq + 1, Kind: agent.EventStarted}
	}
	p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
	told := func() []int64 {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return slices.Clone(hub.events)
	}
	require.Eventually(t, func() bool { return len(told()) >= 4 }, 10*time.Second, 10*time.Millisecond)
	require.Equal(t, []int64{1, 2, 2, 3}, told())
	_, busy := p.busy.Load(limitedRun)
	require.True(t, busy, "the session is still followed")
	require.False(t, s.detached.Load())
	hub.mu.Lock()
	again, missed := hub.again, hub.missed
	hub.mu.Unlock() // before a failure ends the test: the hub's handlers wait for it
	require.GreaterOrEqual(t, again, 2*time.Second, "not before the time the hub named")
	require.Greater(t, missed, 5, "the beats go on")
}

// answeredSession has nothing pending once it got its answer, as a real one.
type answeredSession struct{ askingSession }

func (s *answeredSession) Pending() []agent.Approval {
	if len(s.got) > 0 {
		return nil
	}
	return s.askingSession.Pending()
}

// A refusal for their number decides nothing: the rules, a decision, the verdict of the judge
// and the list for the owner are all sent again, and the owner is not asked instead.
func TestApprovalRelay_ARateLimitIsNoAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		op    string
		rules []string
		judge bool
	}{
		"the rules":          {op: proto.ApprovalRules, rules: []string{"allow Bash(make *)"}},
		"a rule's decision":  {op: proto.ApprovalSettle, rules: []string{"allow Bash(make *)"}},
		"the judge's answer": {op: proto.ApprovalJudge, judge: true},
		"the owner's answer": {op: proto.ApprovalSync},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var refused atomic.Bool
			var cards atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q proto.ApprovalExchange
				if json.NewDecoder(r.Body).Decode(&q) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if q.Op == c.op && (q.Op != proto.ApprovalSync || len(q.Pending) > 0) && refused.CompareAndSwap(false, true) {
					w.Header().Set("Retry-After", "1")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				out := proto.ApprovalReply{Rules: c.rules}
				if c.judge {
					out.Judge = &proto.JudgeTask{Title: "Fix", Folder: "/work"}
				}
				if q.Op == proto.ApprovalSync && len(q.Pending) > 0 {
					cards.Add(1)
					q.Pending[0].Decision = proto.Allow
					out.Pending = q.Pending
				}
				_ = json.NewEncoder(w).Encode(out)
			}))
			t.Cleanup(srv.Close)
			pool := &keeperPool{hub: NewClient(srv.URL, "token"), log: zap.NewNop(), judge: &judge{Ask: func(context.Context, string, string, string) (string, error) {
				return `{"decision":"allow","reason":"a build"}`, nil
			}}}
			s, relay := &answeredSession{}, &approvalRelay{codex: true}
			relay.learn(&agent.Event{})
			relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
			ctx, run := proto.WithLeaseEpoch(t.Context(), 1), bson.NewObjectID().Hex()
			var at time.Time // of the refusal
			require.Eventually(t, func() bool {
				if err := relay.sync(ctx, pool, s, run, "session", 1); err != nil {
					t.Error(err)
				}
				if refused.Load() && at.IsZero() {
					at = utc.Now()
				}
				return len(s.got) > 0
			}, pollQuiet+10*time.Second, 10*time.Millisecond)
			require.True(t, refused.Load())
			require.GreaterOrEqual(t, utc.Now().Sub(at), 900*time.Millisecond, "not before the time the hub named")
			require.Equal(t, []agent.Decision{{Allow: true}}, s.got)
			if c.op != proto.ApprovalSync {
				require.Zero(t, cards.Load(), "the owner is not asked")
			}
		})
	}
}

// loggedSession follows a real event log, which keeps only a few events.
type loggedSession struct {
	talkingSession
	log *agent.EventLog
}

func (s *loggedSession) Events(ctx context.Context, after int64) (<-chan agent.Event, error) {
	return s.log.Follow(ctx, after)
}

// What the agent writes during a refusal passes the size of the host's log: the session
// goes on, and the hub gets each event once, in order.
func TestFollow_ARefusalLongerThanTheLogKeepsEveryEvent(t *testing.T) {
	t.Parallel()
	hub := &limitedHub{}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	p := &keeperPool{beat: 50 * time.Millisecond}
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "fixture"), &Config{DataDir: t.TempDir(), KeeperSessions: true, MaxRuns: 1}, zap.NewNop(), p)
	t.Cleanup(shutdown)
	s := &loggedSession{log: agent.NewEventLog(4, 0)}
	s.log.Append(agent.Event{Kind: agent.EventStarted})
	s.log.Append(agent.Event{Kind: agent.EventStarted})
	p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
	count := func() int {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.events)
	}
	require.Eventually(t, func() bool { return count() == 2 }, 5*time.Second, time.Millisecond)
	for range 30 { // the hub refused the second: these come while it waits
		s.log.Append(agent.Event{Kind: agent.EventStarted})
		time.Sleep(10 * time.Millisecond)
	}
	want := []int64{1, 2}
	for seq := int64(2); seq <= 32; seq++ {
		want = append(want, seq)
	}
	require.Eventually(t, func() bool { return count() >= len(want) }, 10*time.Second, 10*time.Millisecond)
	hub.mu.Lock()
	got := slices.Clone(hub.events)
	hub.mu.Unlock()
	require.Equal(t, want, got)
	require.False(t, s.detached.Load())
}
