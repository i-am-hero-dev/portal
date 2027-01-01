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

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// silentHub gives no answer to reports while away.
type silentHub struct {
	autoHub
	away    atomic.Bool
	waiting atomic.Int32 // reports of a waiting run it did not answer
}

func (h *silentHub) mock(t *testing.T) *mocks.Transport {
	t.Helper()
	s := h.script(t)
	s.report = h.report
	return hubMock(t, s)
}

func (h *silentHub) report(ctx context.Context, id string, rep *proto.Report) (*proto.ReportReply, error) {
	if h.away.Load() {
		if rep.State == model.RunWaiting {
			h.waiting.Add(1)
			h.tell()
		}
		return nil, errors.New("connection refused")
	}
	return h.autoHub.report(ctx, id, rep)
}

// A hands-on run can wait for its owner for days. The machine stays awake for
// it only while the hub hears of the run.
func TestHandsOn_AwakeOnlyWhileTheHubHearsOfIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		require.NoError(t, os.Mkdir(filepath.Join(home, ".claude"), 0o700))
		var held atomic.Int32
		var quit atomic.Bool
		hub := &silentHub{autoHub: autoHub{run: &proto.Run{ID: runA, TaskKey: "DEMO-1", Mode: model.ModeHandsOn}}}
		l := newLoop(t, hub.mock(t))
		l.Beat, l.HerdrPoll = 50*time.Millisecond, 25*time.Millisecond
		l.giveUp = time.Second
		l.awake = func(*zap.Logger) func() { held.Add(1); return func() { held.Add(-1) } }
		l.Herdr = &Herdr{Run: func(_ context.Context, args ...string) ([]byte, error) {
			switch {
			case args[0] == "herdr-app" && args[2] == "space.new":
				return []byte(`{"space":"sp1","tab":"tb1","terminal":"t7"}`), nil
			case args[0] == "hc" && args[1] == "get" && quit.Load():
				return []byte(`{"state":"exited"}`), nil
			case args[0] == "hc" && args[1] == "get":
				return []byte(`{"state":"live","status":{"app":"claude-code","state":"blocked"},"foreground":{"argv":["claude"]}}`), nil
			}
			return []byte(`{"ok":true}`), nil
		}}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- l.Leases(ctx) }()
		defer func() { cancel(); require.NoError(t, <-done); require.Zero(t, held.Load()) }()
		soon := func(cond func() bool, what string) {
			t.Helper()
			deadline := time.After(20 * time.Second)
			for {
				synctest.Wait()
				if cond() {
					return
				}
				select {
				case <-hub.news():
				case <-deadline:
					t.Fatal(what)
				}
			}
		}

		soon(func() bool { return hub.last().State == model.RunWaiting }, "the run waits for its owner")
		time.Sleep(l.giveUp + l.giveUp/2)
		require.EqualValues(t, 1, held.Load(), "a wait that the hub hears of keeps the machine awake")

		hub.away.Store(true)
		soon(func() bool { return hub.waiting.Load() >= 3 }, "reports without an answer")
		require.EqualValues(t, 1, held.Load(), "a short gap changes nothing")
		soon(func() bool { return held.Load() == 0 }, "the hub gave the run up: the machine may sleep")

		hub.away.Store(false)
		soon(func() bool { return held.Load() == 1 }, "the hub hears of the run again")

		quit.Store(true)
		soon(func() bool { return hub.last().State == model.RunCleaned }, "the run ends")
		soon(func() bool { return held.Load() == 0 }, "and the machine may sleep")
	})
}
