package runnercli

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
	"iamhero.dev/pkg/utc"
)

// errReset is what the first request after a sleep of the machine ends with.
var errReset = &url.Error{Op: "Post", URL: "https://hub.test/lease", Err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}}

// resetHub fails its first requests for work.
type resetHub struct {
	scriptHub
	fails []error
}

func (h *resetHub) mock(t *testing.T) *mocks.Transport {
	t.Helper()
	s := h.script(t)
	s.lease = h.lease
	return hubMock(t, s)
}

func (h *resetHub) lease(ctx context.Context) (*proto.Run, error) {
	h.mu.Lock()
	if len(h.fails) > 0 {
		err := h.fails[0]
		h.fails = h.fails[1:]
		h.mu.Unlock()
		return nil, err
	}
	h.mu.Unlock()
	return h.scriptHub.lease(ctx)
}

// Two requests in a row are reset: the run is there within seconds.
func TestLeases_AResetIsTriedAgainWithinSeconds(t *testing.T) {
	t.Parallel()
	core, logs := observer.New(zap.WarnLevel)
	hub := &resetHub{scriptHub: scriptHub{runs: []*proto.Run{{ID: runA, Mode: model.ModeTest}}, folders: map[string]bool{}}, fails: []error{errReset, errReset}}
	l := newLoop(t, hub.mock(t), "true")
	l.Log = zap.New(core)
	since := utc.Stopwatch()
	taken := time.Duration(0)
	runUntil(t, l, func() bool {
		if taken == 0 && len(hub.states()) > 0 {
			taken = since()
		}
		return taken > 0
	})
	assert.Less(t, taken, leasePause, "sooner than the wait after another failure")
	assert.Len(t, logs.FilterMessageSnippet("lease failed").All(), 2)
}

func TestLeaseFailed_HowLongItWaits(t *testing.T) {
	refused := &HubError{Status: http.StatusInternalServerError}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // it does not wait here: the log says for how long it would
	for name, c := range map[string]struct {
		errs []error
		want []time.Duration
	}{
		"resets in a row":        {[]error{errReset, errReset, errReset, errReset}, []time.Duration{leaseAgain[0], leaseAgain[1], leasePause, leasePause}},
		"the hub answers a 500":  {[]error{refused, refused}, []time.Duration{leasePause, leasePause}},
		"a 500 between resets":   {[]error{errReset, refused, errReset}, []time.Duration{leaseAgain[0], leasePause, leaseAgain[0]}},
		"an answer it can't use": {[]error{errors.New("decode")}, []time.Duration{leasePause}},
	} {
		core, logs := observer.New(zap.WarnLevel)
		l, lost := &Loop{Log: zap.New(core)}, 0
		for _, err := range c.errs {
			lost = l.leaseFailed(ctx, lost, err)
		}
		got := make([]time.Duration, 0, len(c.want))
		for _, e := range logs.All() {
			d, ok := e.ContextMap()["nextTry"].(time.Duration)
			require.True(t, ok, name)
			got = append(got, d)
		}
		assert.Equal(t, c.want, got, name)
	}
}

// The clock of the timers stands still in a sleep and the time of day goes on.
func TestSleepLog(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	wall, awake := time.Date(2026, 12, 29, 3, 36, 31, 0, time.UTC), time.Duration(0)
	s := newSleepLog(func() (time.Time, time.Duration) { return wall, awake }, zap.New(core))
	pass := func(day, timers time.Duration) {
		wall, awake = wall.Add(day), awake+timers
		s.look()
	}
	pass(25*time.Second, 25*time.Second)
	pass(30*time.Second, 25*time.Second) // the time of day was corrected
	pass(-time.Hour, time.Second)
	require.Empty(t, logs.All())
	pass(17*time.Minute, 20*time.Second)
	require.Len(t, logs.All(), 1)
	assert.Equal(t, 16*time.Minute+40*time.Second, logs.All()[0].ContextMap()["slept"])
	pass(25*time.Second, 25*time.Second)
	assert.Len(t, logs.All(), 1, "once for a sleep")
}

// The loop itself looks at the clocks between two requests.
func TestLeases_TellsOfASleep(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, Mode: model.ModeTest}}, folders: map[string]bool{}}
	l := newLoop(t, hub.mock(t), "true")
	l.Log = zap.New(core)
	day := time.Date(2026, 12, 29, 3, 36, 31, 0, time.UTC)
	l.clocks = func() (time.Time, time.Duration) { day = day.Add(time.Minute); return day, 0 }
	runUntil(t, l, func() bool { s := hub.states(); return len(s) > 0 && s[len(s)-1] == model.RunCleaned })
	assert.NotEmpty(t, logs.FilterMessageSnippet("the machine was asleep").All())
}
