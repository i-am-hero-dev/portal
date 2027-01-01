//go:build night

package runnercli

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The machine may not fall asleep while a session is open: not while it waits
// for a person, not while the hub is away. After the session it may again.
func TestHostedSession_KeepsTheMachineAwake(t *testing.T) {
	t.Parallel()
	var held atomic.Int32
	var away atomic.Bool
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		e.awake = func(*zap.Logger) func() {
			held.Add(1)
			return func() { held.Add(-1) }
		}
		e.reported = func(*proto.Report, string) bool { return away.Load() }
	})
	holds := func(n int32) {
		t.Helper()
		eventually(t, func() bool { return held.Load() == n }, 20*time.Second, 10*time.Millisecond)
	}
	holds(1)

	e.stop()
	require.Zero(t, held.Load(), "a runner that stopped holds nothing")

	away.Store(true)
	e.pool = e.open()
	holds(1)
	away.Store(false)
	press := e.web("one more thing")
	require.NoError(t, e.cmds.SendOnWeb(e.person(), press))
	e.executed(press.ID) // so the session is followed again
	holds(1)

	e.stop()
	away.Store(true)
	e.giveUp = time.Second
	e.pool = e.open()
	holds(1)
	holds(0)
	require.EqualValues(t, 1, e.pool.active.Load(), "the tries go on, but the machine may sleep")
	away.Store(false)
	holds(1)

	e.finishes()
	holds(0)
}
