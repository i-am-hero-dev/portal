package runnercli

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/codex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

func limitedCodex(t *testing.T, lines ...string) *followed {
	t.Helper()
	dir := t.TempDir()
	codexFile(t, dir, "thread-1", "thread-1", lines...)
	s, err := codex.Open(codex.Config{ID: "s1", Socket: "/nowhere.sock", Cwd: dir, ThreadID: "thread-1", ApprovalPolicy: "on-request", Sandbox: "read-only"})
	require.NoError(t, err)
	return &followed{run: runA, id: "s1", s: &hostedCodex{Session: s, sessions: dir}}
}

// The text of a Codex turn is the agent's own: a turn that was cut off while it quoted
// a limit did not meet one.
func TestStopOf_OnlyTheErrorOfCodex(t *testing.T) {
	t.Parallel()
	p, reset := &keeperPool{log: zap.NewNop()}, utc.Now().Add(5*time.Hour).Truncate(time.Second)
	f := limitedCodex(t, turnBegun, fmt.Sprintf(`{"timestamp":"2026-12-01T10:00:02.000Z","type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":{"primary":{"used_percent":100,"resets_at":%d},"secondary":null}}}`, reset.Unix()))
	quoted := &agent.TurnResult{IsError: true, Text: "You've hit your usage limit. Try again at 5:00 PM. is what the test expects"}
	assert.Nil(t, p.stopOf(f, &agent.Event{Kind: agent.EventTurnEnd, Turn: quoted}))
	assert.Nil(t, p.stopOf(f, &agent.Event{Kind: agent.EventTurnEnd, Turn: quoted, Err: "stream disconnected"}))

	stop := p.stopOf(f, &agent.Event{Kind: agent.EventTurnEnd, Turn: quoted, Err: "You've hit your usage limit."})
	require.NotNil(t, stop)
	assert.Equal(t, reset, stop.ResetAt, "what Codex measured of its login")
}

// Codex takes no message IDs: whether it got the message shows in its thread.
func TestGoOnCodex_AMessageThatArrivedIsNotSentAgain(t *testing.T) {
	t.Parallel()
	p, f := &keeperPool{log: zap.NewNop()}, limitedCodex(t, turnBegun, turnDone, turnBegun, answered("done"))
	f.limit = &hostedLimit{GoOn: &goOnMessage{Turns: 1}}
	require.NoError(t, p.goOn(t.Context(), f), "a second send would need a host")
	events, err := f.s.Log().Since(0)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, agent.EventTurnEnd, events[0].Kind, "that turn ended while nobody listened")
	assert.Equal(t, "done", events[0].Turn.Text)
}

// A message that never gets through ends the session: a run that waits for ever would
// hold its review and its login.
func TestSyncLimit_GivesUpAfterManyTries(t *testing.T) {
	t.Parallel()
	p, f := &keeperPool{log: zap.NewNop(), data: t.TempDir()}, limitedCodex(t, turnBegun)
	require.NoError(t, os.MkdirAll(keeperBase(p.data, f.run), 0o700))
	f.s.(*hostedCodex).sessions = "\x00" // its thread cannot be read
	f.slot = &runSlot{p: p, release: func() {}}
	f.limit = &hostedLimit{told: true, Said: "usage limit"}
	for try := range maxGoOn {
		require.False(t, f.limit.Over, try)
		f.limit.Until = utc.Now().Add(-time.Second)
		p.syncLimit(t.Context(), f)
	}
	require.True(t, f.limit.Over)
	saved, err := readLimit(keeperBase(p.data, f.run))
	require.NoError(t, err)
	require.True(t, saved.Over, "a restart does not begin again")
}

// Work with a login that is free goes on while sandboxed runs wait for theirs.
func TestPark_AWaitingRunTakesNoPlace(t *testing.T) {
	t.Parallel()
	l := newLoop(t, (&autoHub{}).mock(t))
	l.keepers = &keeperPool{places: places{limit: 1, others: l.working}}
	l.active = 1
	require.False(t, mayLease(l.keepers))
	back, gone := l.park()
	require.True(t, mayLease(l.keepers))
	l.active++ // the new run
	l.keepers.endLease()
	require.False(t, back())
	l.active--
	require.False(t, mayLease(l.keepers), "the free place is for the one that waited")
	require.True(t, back())
	require.Equal(t, 1, working(l))
	gone()
	require.Equal(t, 1, working(l))

	_, gone = l.park()
	gone()
	require.Equal(t, 1, working(l), "a stopped one is counted until it is cleaned up")
}
