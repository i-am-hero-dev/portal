package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/codex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// A stream that breaks while the runner goes on leaves the session attached, so the follower
// can still interrupt the turn. After another failure nothing more may be added to the log.
func TestDrain_OnlyABrokenStreamLeavesTheSessionToInterrupt(t *testing.T) {
	for name, tc := range map[string]struct {
		failed      error
		interrupted bool
	}{
		"the stream broke": {errStreamClosed, true},
		"the hub is away":  {errors.New("hub away"), false},
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "cx") // a unix socket has a short path
			require.NoError(t, err)
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			sock := filepath.Join(dir, "s")
			var interrupted atomic.Bool
			serveUnix(t, sock, fakeAppServer(false, func(method string) (string, []string) {
				switch method {
				case "thread/resume":
					return `{"thread":{"id":"t","status":{"type":"active"},"turns":[{"id":"u","status":"inProgress"}]}}`, nil
				case "turn/interrupt":
					interrupted.Store(true)
					return `{}`, []string{`{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"interrupted"}}}`}
				}
				return `{}`, nil
			}))
			s, err := codex.Open(codex.Config{ID: "session", Socket: sock, Cwd: dir, ThreadID: "t"})
			require.NoError(t, err)
			require.NoError(t, s.Attach(t.Context()))
			p, _ := eventPool(t, &eventHub{})
			f := &followed{run: limitedRun, id: "session", epoch: 7, s: &hostedCodex{Session: s, sessions: dir}}
			pub := &KeeperPublisher{hub: p.hub, run: f.run, session: f.id, epoch: f.epoch, log: zap.NewNop()}

			p.drain(t.Context(), f, pub, &approvalRelay{codex: true}, tc.failed)

			require.NoError(t, s.Stop(t.Context()))
			assert.Equal(t, tc.interrupted, interrupted.Load())
		})
	}
}

// slowPost answers each request of events after longer than a poll.
func slowPost(context.Context) int {
	time.Sleep(4 * time.Second)
	return 0
}

// Sends that each take longer than a poll do not keep the commands waiting.
func TestFollow_CommandsGetTheirTurnDuringLongSends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{events: slowPost}
		p, stop := eventPool(t, hub)
		s := &talkingSession{events: make(chan agent.Event)}
		p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
		for seq := int64(1); seq <= 120; seq++ { // two a second for a minute
			time.Sleep(time.Second / 2)
			s.events <- agent.Event{Seq: seq, Kind: agent.EventText}
		}
		hub.mu.Lock()
		asked := hub.calls["commands"]
		hub.mu.Unlock()
		stop()
		assert.GreaterOrEqual(t, asked, 10) // after each send of 4 s
	})
}

// A note that cannot be written does not keep the later events from being noted and kept,
// and nothing is confirmed past it: not at the stop, and not by the next runner.
func TestDrain_NothingIsConfirmedPastAFailedNote(t *testing.T) {
	for name, path := range map[string]func(p *keeperPool) string{
		"the note of a turn": func(p *keeperPool) string { return turnNote(p.data, limitedRun) },
		"the usage limit":    func(p *keeperPool) string { return limitNote(keeperBase(p.data, limitedRun)) },
	} {
		t.Run(name, func(t *testing.T) {
			hub := &eventHub{}
			p, _ := eventPool(t, hub)
			file := filepath.Join(t.TempDir(), "passes.json")
			f, log := codexFollowed(t, &reviewPasses{file: file})
			require.NoError(t, os.WriteFile(path(p), []byte("not json"), 0o600))
			f.slot = p.newSlot(f.s) // as follow does
			log.Append(agent.Event{Kind: agent.EventAccepted, Text: "go"})
			log.Append(reviewVerdict)
			log.Append(agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}})
			pub, err := p.publisher(f)
			require.NoError(t, err)
			stopped, cancel := context.WithCancel(t.Context())
			cancel()

			p.drain(stopped, f, pub, &approvalRelay{codex: true}, nil)

			assert.Empty(t, hub.seen())
			kept, err := p.readKept(f.run)
			require.NoError(t, err)
			assert.Len(t, kept.Events, 3)
			passes, err := loadPasses(file)
			require.NoError(t, err)
			require.NotNil(t, passes, "the verdict is not noted")
			assert.True(t, passes.Posted)
			if name == "the note of a turn" { // the next runner notes again before it sends
				require.Error(t, p.opening(t.Context(), f, pub))
				assert.Empty(t, hub.seen())
			}
		})
	}
}

// A limit that could not be saved is not taken as noted: the next try saves it.
func TestNoteLimit_AFailedSaveIsNotedAgain(t *testing.T) {
	p, _ := eventPool(t, &eventHub{})
	f, _ := codexFollowed(t, nil)
	require.NoError(t, os.MkdirAll(limitNote(keeperBase(p.data, f.run)), 0o700)) // no file can go here
	ev := agent.Event{Seq: 3, Kind: agent.EventTurnEnd, Err: "You've hit your usage limit. Try again at 5:00 PM.",
		Turn: &agent.TurnResult{IsError: true}}

	require.Error(t, p.noteLimit(f, &ev))
	require.Error(t, p.noteLimit(f, &ev))
	assert.Nil(t, f.limit)
}
