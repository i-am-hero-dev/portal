package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/usagelimit"
	"iamhero.dev/pkg/utc"
)

func limitedLoop(t *testing.T, hub *autoHub, ends ...error) (l *Loop, got *[]AgentRun) {
	t.Helper()
	hub.run = &proto.Run{ID: runA, TaskKey: "DEMO-1", Mode: model.ModeAuto, MCPToken: "ihr_run", EndpointBase: "https://gateway.example.com", EndpointKey: "ck-12345678"}
	l, got = newLoop(t, hub.mock(t)), &[]AgentRun{}
	l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
		n := len(*got)
		*got = append(*got, *a)
		if n == len(ends)-1 && ends[n] == nil {
			require.NoError(t, os.WriteFile(filepath.Join(a.Workspace, "result.md"), []byte("done"), 0o600))
		}
		done := make(chan error, 1)
		done <- ends[n]
		return done, func() {}, nil
	}
	return l, got
}

// The run waits, says so, and goes on in the same conversation. It ends as if
// there had been no limit.
func TestAuto_WaitsForTheUsageLimit(t *testing.T) {
	t.Parallel()
	hub, stop := &autoHub{}, &usagelimit.Stop{Said: "You've hit your session limit"}
	l, got := limitedLoop(t, hub, stop, stop, nil)
	l.limitPause = 50 * time.Millisecond
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })

	require.Len(t, *got, 3)
	assert.Empty(t, (*got)[0].GoOn)
	for _, a := range (*got)[1:] {
		assert.Equal(t, afterLimit, a.GoOn)
		assert.Equal(t, afterLimit, a.Prompt())
		assert.Equal(t, (*got)[0].SessionID, a.SessionID)
		assert.Subset(t, a.claudeArgs(""), []string{"--resume", a.SessionID})
	}
	assert.Equal(t, 1, hub.handover)
	waited, after := 0, false
	for _, rep := range hub.reports {
		assert.Empty(t, rep.Error)
		if rep.LimitUntil != nil {
			assert.Equal(t, model.RunRunning, rep.State)
			waited++
		}
		after = after || waited > 0 && rep.LimitUntil == nil && rep.State == model.RunRunning
	}
	assert.GreaterOrEqual(t, waited, 2)
	assert.True(t, after, "the hub hears that the wait is over")
}

// A weekly limit is waited for too: the run goes on in the same conversation after
// three days.
func TestAuto_WaitsDaysForTheReset(t *testing.T) {
	t.Parallel()
	reset := utc.Now().Add(72 * time.Hour)
	hub := &autoHub{}
	l, got := limitedLoop(t, hub, &usagelimit.Stop{Said: "You've hit your weekly limit", ResetAt: reset}, nil)
	l.limitPause = 50 * time.Millisecond
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })
	require.Len(t, *got, 2)
	assert.Equal(t, (*got)[0].SessionID, (*got)[1].SessionID)
	assert.Equal(t, afterLimit, (*got)[1].GoOn)
	assert.Equal(t, 1, hub.handover)
	for _, rep := range hub.reports {
		assert.Empty(t, rep.Error)
	}
	assert.Greater(t, maxRunLife, 2*usagelimit.MaxWait, "its reports outlive the wait")
}

// Only a limit that names no reset for a day, or comes back for ever, ends the run.
func TestLimitWait_GivesUp(t *testing.T) {
	t.Parallel()
	l, shown := newLoop(t, (&autoHub{}).mock(t)), &reported{}
	var told []*time.Time
	w := l.newLimitWait(shown, func(string, *int) (*proto.ReportReply, error) {
		told = append(told, shown.getLimit())
		return &proto.ReportReply{}, nil
	}, l.Log)
	far := &usagelimit.Stop{Said: "You've hit your weekly limit", ResetAt: utc.Now().Add(20 * 24 * time.Hour)}
	_, err := w.run(t.Context(), func(string) (int, error) { return 1, far })
	require.ErrorIs(t, err, far)
	require.Len(t, told, 1)
	require.NotNil(t, told[0], "the hub knows the limit all the same")
	assert.Nil(t, shown.getLimit(), "what the run does after it is no wait")
}

// The event of the stream names the reset that the message leaves out.
func TestToldByAgent_TheLimitsOfItsLogin(t *testing.T) {
	t.Parallel()
	reset := utc.Now().Add(3 * time.Hour).Truncate(time.Second)
	var told toldByAgent
	told.add(claudecli.ParseStreamLine(fmt.Appendf(nil, `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d}}`, reset.Unix())))
	told.add(claudecli.ParseStreamLine([]byte(`{"type":"result","is_error":true,"result":"You've hit your session limit"}`)))
	var stop *usagelimit.Stop
	require.ErrorAs(t, atLimit("You've hit your session limit", true, nil, told.limits), &stop)
	assert.Equal(t, reset, stop.ResetAt)
}

func TestLimitWait_AStopEndsTheWait(t *testing.T) {
	t.Parallel()
	l := newLoop(t, (&autoHub{}).mock(t))
	starts := 0
	w := l.newLimitWait(&reported{}, func(string, *int) (*proto.ReportReply, error) { return &proto.ReportReply{Cancel: true}, nil }, l.Log)
	_, err := w.run(t.Context(), func(string) (int, error) {
		starts++
		return 1, &usagelimit.Stop{Said: "You've hit your usage limit"}
	})
	require.ErrorIs(t, err, errRunStopped)
	require.Equal(t, 1, starts)
}

func TestAtLimit(t *testing.T) {
	t.Parallel()
	failed := errors.New("exit status 1")
	none, usedUp := usagelimit.Measured{}, usagelimit.Measured{Refused: true, ResetAt: utc.Now().Add(time.Hour)}
	var stop *usagelimit.Stop
	require.ErrorAs(t, atLimit("You've hit your usage limit", true, failed, none), &stop)
	require.Equal(t, failed, atLimit("You've hit your usage limit", false, failed, usedUp), "the agent's own answer")
	require.Equal(t, failed, atLimit("Prompt is too long", true, failed, usedUp))
	require.Equal(t, failed, atLimit("API Error: 429 slow down", true, failed, none), "a short throttling")
	require.ErrorAs(t, atLimit("API Error: 429 slow down", true, failed, usedUp), &stop)
	require.Equal(t, usedUp.ResetAt, stop.ResetAt)
	require.NoError(t, atLimit("done", false, nil, none))
}

func TestRunSlot_LendsItsPlace(t *testing.T) {
	t.Parallel()
	awake := 0
	p := &keeperPool{awake: func(*zap.Logger) func() { awake++; return func() { awake-- } }}
	s := &runSlot{p: p}
	for _, step := range []struct {
		do            func()
		active, awake int
	}{{s.take, 1, 1}, {s.lend, 0, 1}, {s.lend, 0, 1}, {s.take, 1, 1}, {s.lend, 0, 1}, {s.leave, 0, 0}, {s.lend, 0, 0}, {s.take, 1, 1}, {s.leave, 0, 0}} {
		step.do()
		assert.EqualValues(t, step.active, p.active.Load())
		assert.Equal(t, step.awake, awake)
	}
}

// With the runner full, a session goes on after the reset only when a place is free.
func TestRunSlot_AfterALimitItWaitsForAPlace(t *testing.T) {
	t.Parallel()
	p := &keeperPool{awake: func(*zap.Logger) func() { return func() {} }, places: places{limit: 1}}
	waits, other := &runSlot{p: p}, &runSlot{p: p}
	waits.take()
	waits.lend()
	require.True(t, other.tryTake())
	require.False(t, waits.tryTake())
	other.leave()
	require.False(t, mayLease(p), "the free place is for the one that asked")
	require.True(t, waits.tryTake())
	assert.EqualValues(t, 1, p.active.Load())
}
