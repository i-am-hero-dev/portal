package runnercli

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/codex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// answered is the line with which Codex ends a turn in its file.
func answered(text string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-01T10:00:01.000Z","type":"event_msg","payload":{"type":"task_complete","last_agent_message":%q}}`, text)
}

// idleCodex is a session that a new runner resumed: its thread has no turn in progress.
func idleCodex(t *testing.T, passes *reviewPasses, lines ...string) *hostedCodex {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ihx-") // the path of a socket has to be short
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	codexFile(t, dir, "thread-1", "thread-1", lines...)
	socket := filepath.Join(dir, "sock")
	listener, err := new(net.ListenConfig).Listen(t.Context(), "unix", socket)
	require.NoError(t, err)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		for {
			_, raw, e := conn.Read(r.Context())
			var call struct{ ID json.RawMessage }
			if e != nil || json.Unmarshal(raw, &call) != nil {
				return
			}
			if call.ID != nil {
				reply := fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"thread-1","status":{"type":"idle"}}}}`, call.ID)
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(reply))
			}
		}
	}))
	_ = srv.Listener.Close()
	srv.Listener = listener
	srv.Start()
	t.Cleanup(srv.Close)
	s, err := codex.Open(codex.Config{ID: "s1", Socket: socket, Cwd: dir, ThreadID: "thread-1"})
	require.NoError(t, err)
	require.NoError(t, s.Attach(t.Context()))
	t.Cleanup(s.Detach)
	return &hostedCodex{Session: s, sessions: dir, threadFile: filepath.Join(dir, "thread"), passes: passes}
}

// lastEvent is what the follower of the session reads last.
func lastEvent(t *testing.T, s *hostedCodex) agent.Event {
	t.Helper()
	require.True(t, s.ready())
	events, err := s.Log().Since(0)
	require.NoError(t, err)
	require.NotEmpty(t, events)
	return events[len(events)-1]
}

func TestReady_TakesTheTurnThatEndedMeanwhile(t *testing.T) {
	t.Parallel()
	l := passesOf(t, nil)
	ev := lastEvent(t, idleCodex(t, l, turnBegun, answered(found("a"))))
	require.Equal(t, agent.EventTurnEnd, ev.Kind)
	require.False(t, ev.Turn.IsError)
	require.Contains(t, l.after(ev.Turn, 0.1), `"root_cause":"a"`, "the review goes on with what it found")
	require.Len(t, l.Passes, 1)
}

func TestReady_ATurnIsTakenOnce(t *testing.T) {
	t.Parallel()
	l := passesOf(t, nil)
	due := l.after(&agent.TurnResult{Text: found("a")}, 0.1)
	l.Turns = 1
	require.NoError(t, l.save())

	l, err := loadPasses(l.file)
	require.NoError(t, err)
	ev := lastEvent(t, idleCodex(t, l, turnBegun, answered(found("a"))))
	require.Equal(t, due, l.after(ev.Turn, 0), "the message that was not sent")
	require.Len(t, l.Passes, 1)

	l, err = loadPasses(l.file)
	require.NoError(t, err)
	ev = lastEvent(t, idleCodex(t, l, turnBegun, answered(found("a")), turnBegun, answered(found("b"))))
	require.Contains(t, l.after(ev.Turn, 0), `"root_cause":"b"`, "the message had arrived")
	require.Len(t, l.Passes, 2)
}

func TestReady_AStoppedTurnFailed(t *testing.T) {
	t.Parallel()
	for _, end := range []string{turnStopped, turnDone} {
		ev := lastEvent(t, idleCodex(t, nil, turnBegun, answered("the turn before"), turnBegun, end))
		require.Equal(t, agent.EventTurnEnd, ev.Kind)
		assert.True(t, ev.Turn.IsError)
		assert.Empty(t, ev.Turn.Text)
	}
}

func TestReady_ATurnWithoutAnEndIsLost(t *testing.T) {
	t.Parallel()
	ev := lastEvent(t, idleCodex(t, nil, turnBegun, answered("the turn before"), turnBegun))
	require.Equal(t, agent.EventExited, ev.Kind)
	require.Equal(t, noEnd, ev.Err)
}

// A limit that ended the turn meanwhile makes the session wait, as when the runner listens.
func TestReady_AUsageLimitThatEndedTheTurnIsOne(t *testing.T) {
	t.Parallel()
	reset := utc.Now().Add(time.Hour).Truncate(time.Second)
	limits := fmt.Sprintf(`{"timestamp":"2026-12-01T10:00:00.500Z","type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":{"primary":{"used_percent":100,"resets_at":%d},"secondary":null}}}`, reset.Unix())
	p := &keeperPool{log: zap.NewNop()}
	for end, limited := range map[string]bool{turnDone: true, turnStopped: false, answered("done"): false} {
		s := idleCodex(t, nil, turnBegun, limits, end)
		ev := lastEvent(t, s)
		stop := p.stopOf(&followed{run: runA, s: s}, &ev)
		require.Equal(t, limited, stop != nil, end)
		if limited {
			require.Equal(t, reset, stop.ResetAt)
		}
	}
}

// The number of the turn is kept with what is asked next.
func TestNextTurn_NotesTheTurnItTook(t *testing.T) {
	t.Parallel()
	l := passesOf(t, nil)
	l.Asked, l.Reminded = true, true // so nothing is sent
	s := idleCodex(t, l, turnBegun, turnDone, turnBegun, answered("done"))
	more, why, err := (&keeperPool{}).nextTurn(t.Context(), &followed{run: runA}, s, &KeeperPublisher{}, &agent.Event{Turn: &agent.TurnResult{Text: "done"}})
	require.NoError(t, err)
	require.False(t, more)
	require.Empty(t, why)
	saved, err := loadPasses(l.file)
	require.NoError(t, err)
	require.Equal(t, 2, saved.Turns)
}
