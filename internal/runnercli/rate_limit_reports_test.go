package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// scriptedHub answers without a network, so that a test can use a clock of its own.
type scriptedHub struct {
	mu     sync.Mutex
	codes  []int // of the first requests that are no heartbeat; 200 follows
	after  []time.Duration
	loss   []int64 // the numbers of these requests
	beats  []int64
	began  time.Time
	answer any
}

func (h *scriptedHub) RoundTrip(r *http.Request) (*http.Response, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var rep proto.Report
	if err := json.NewDecoder(r.Body).Decode(&rep); err != nil {
		return nil, err
	}
	code := http.StatusOK
	if rep.State == model.RunPreparing && rep.KeeperIssue == "" {
		h.beats = append(h.beats, rep.Number)
	} else {
		if n := len(h.after); n < len(h.codes) {
			code = h.codes[n]
		}
		h.after, h.loss = append(h.after, utc.Now().Sub(h.began)), append(h.loss, rep.Number)
	}
	body, err := json.Marshal(h.answer)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: code, Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader(string(body))), Request: r}, nil
}

func scriptedPool(answer any, codes ...int) (*keeperPool, *scriptedHub) {
	hub := &scriptedHub{codes: codes, began: utc.Now(), answer: answer}
	c := NewClient("http://hub.test", "paired")
	c.http.Transport = hub
	return &keeperPool{hub: c, log: zap.NewNop()}, hub
}

const busy = http.StatusTooManyRequests

func TestReportCleaned_OutlastsARateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, hub := scriptedPool(proto.ReportReply{}, busy, busy)
		require.NoError(t, p.reportCleaned(proto.WithLeaseEpoch(t.Context(), 7), "run", "session", ""))
		require.Equal(t, []time.Duration{0, time.Minute, 2 * time.Minute}, hub.after)

		stopped, cancel := context.WithCancel(proto.WithLeaseEpoch(t.Context(), 7))
		cancel()
		p, hub = scriptedPool(proto.ReportReply{}, busy)
		require.ErrorIs(t, p.reportCleaned(stopped, "run", "session", ""), context.Canceled)
		require.Equal(t, []time.Duration{0}, hub.after, "a runner that stops tries once and does not wait")
	})
}

// goalHost takes the message of a goal turn while the context of the call lives.
type goalHost struct {
	commandHost
	got string
}

func (*goalHost) SetGoal(ctx context.Context, _ string, _ agent.Goal) error { return ctx.Err() }

func (h *goalHost) SendCommand(ctx context.Context, _ string, c agent.Command) (agent.Outcome, error) {
	if ctx.Err() != nil {
		return agent.Outcome{}, ctx.Err()
	}
	h.got = c.Text
	return agent.Outcome{State: agent.Delivered, Keeper: c.Keeper}, nil
}

func (h *goalHost) CommandOutcome(ctx context.Context, _, _ string) (agent.Outcome, error) {
	if h.got == "" {
		return agent.Outcome{}, ctx.Err()
	}
	return agent.Outcome{State: agent.Delivered, Keeper: "keeper"}, ctx.Err()
}

func TestGoalTurn_ItsStartOutlastsARateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, hub := scriptedPool(proto.CommandReply{Grant: true}, busy)
		h := &goalHost{}
		turn := &proto.SessionCommand{ID: "turn", Kind: proto.CommandGoalTurn, Keeper: "keeper", Text: "go on", State: proto.CommandSending, Goal: &proto.SessionGoal{Version: 2}}
		require.True(t, p.startGoalTurn(proto.WithLeaseEpoch(t.Context(), 7), h, "run", "session", proto.CommandReply{Command: turn, Grant: true}))
		require.Equal(t, "go on", h.got)
		require.Equal(t, []time.Duration{0, time.Minute, time.Minute}, hub.after, "the start twice, then the receipt")
	})
}

// A refused loss was not applied: the heartbeat goes on, and the loss gets a number above it.
// One that may have been applied keeps its number, and the heartbeat goes on without one.
func TestKeeperIssue_TheHeartbeatDuringARateLimit(t *testing.T) {
	for name, c := range map[string]struct {
		codes    []int
		numbered bool // the heartbeat during the wait
	}{
		"only refused":               {[]int{busy}, true},
		"perhaps applied, then busy": {[]int{http.StatusInternalServerError, busy}, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, hub := scriptedPool(proto.ReportReply{State: model.RunRunning}, c.codes...)
				told := make(chan error, 1)
				go func() {
					told <- p.hub.keeperIssue(proto.WithLeaseEpoch(t.Context(), 7), t.TempDir(), "run", "session", model.KeeperLost)
				}()
				time.Sleep(20 * time.Second)
				beat, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				_, err := p.hub.Readopt(beat, "run", 7)
				require.NoError(t, err)
				require.NoError(t, <-told)
				require.Len(t, hub.beats, 1)
				first, last := hub.loss[0], hub.loss[len(hub.loss)-1]
				require.Len(t, hub.loss, len(c.codes)+1)
				if c.numbered {
					require.Greater(t, last, hub.beats[0])
				} else {
					require.Zero(t, hub.beats[0], "it does not overtake the loss")
					require.Equal(t, first, last)
				}
			})
		})
	}
}
