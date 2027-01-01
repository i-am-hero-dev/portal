//go:build night

package runnercli

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// awayHub is a session whose hub gives no answer to reports while away.
func awayHub(t *testing.T) (e *sendEnv, away *atomic.Bool, asked *atomic.Int32) {
	t.Helper()
	away, asked = &atomic.Bool{}, &atomic.Int32{}
	e = startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		e.reported = func(*proto.Report, string) bool {
			if away.Load() {
				asked.Add(1)
			}
			return away.Load()
		}
	})
	e.stop()
	away.Store(true)
	return e, away, asked
}

// The hub is away when the runner starts, and comes back while the lease still
// runs. The runner follows the working agent without another restart.
func TestRestartWhileTheHubIsAway(t *testing.T) {
	t.Parallel()
	e, away, asked := awayHub(t)
	e.pool = e.open()
	eventually(t, func() bool { return asked.Load() >= 3 }, 20*time.Second, 10*time.Millisecond)
	_, busy := e.pool.busy.Load(e.run.ID.Hex())
	require.True(t, busy, "the task's folder is still in use")
	require.EqualValues(t, 1, e.pool.active.Load(), "the session still takes its slot")
	away.Store(false)
	press := e.web("one more thing")
	require.NoError(t, e.cmds.SendOnWeb(e.person(), press))
	e.executed(press.ID)
	require.Empty(t, e.fresh().KeeperIssue)
	require.Equal(t, 1, strings.Count(e.log(), "START "), "the agent went on")
	e.finishes()
	eventually(t, func() bool { return e.pool.active.Load() == 0 }, 10*time.Second, 10*time.Millisecond)
}

// The agent died while the runner was down, and the hub is away too.
func TestRestartWhileTheHubIsAwayWithALostAgent(t *testing.T) {
	t.Parallel()
	e, away, asked := awayHub(t)
	e.kill()
	e.pool = e.open()
	eventually(t, func() bool { return asked.Load() >= 3 }, 20*time.Second, 10*time.Millisecond)
	away.Store(false)
	eventually(t, func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second, 50*time.Millisecond)
	press := e.web("")
	require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
	e.executed(press.ID)
	e.finishes()
}

// The runner stops while it still tries, and the hub gave the session up in
// the other case: both end the tries.
func TestHubAwayTriesEnd(t *testing.T) {
	t.Parallel()
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "runner stops", true: "lease expired"}[expired], func(t *testing.T) {
			t.Parallel()
			e, away, asked := awayHub(t)
			e.pool = e.open()
			eventually(t, func() bool { return asked.Load() >= 1 }, 20*time.Second, 10*time.Millisecond)
			if expired {
				r := e.fresh()
				ok, err := e.runs.ExpireKeeper(t.Context(), r, r.LastBeatAt.Add(model.ReadoptionTimeout+time.Hour))
				require.NoError(t, err)
				require.True(t, ok)
				away.Store(false)
			} else {
				e.stop()
				e.stop = func() {}
			}
			eventually(t, func() bool { return e.pool.active.Load() == 0 }, 20*time.Second, 10*time.Millisecond)
			_, busy := e.pool.busy.Load(e.run.ID.Hex())
			require.False(t, busy)
		})
	}
}

// The owner presses Stop while the runner is down or the hub is away. The
// agent ends, although the hub answers the first question with that Stop.
func TestStopPressedWhileNobodyFollows(t *testing.T) {
	t.Parallel()
	for _, hubAway := range []bool{false, true} {
		t.Run(map[bool]string{false: "runner down", true: "hub away"}[hubAway], func(t *testing.T) {
			t.Parallel()
			e, away, asked := awayHub(t)
			e.beat = time.Second
			// listeningAgent never acknowledges an interrupt. Only the
			// restored session needs a shorter wait for that response.
			e.restoreWait = 500 * time.Millisecond
			away.Store(hubAway)
			_, info := e.keeperDir()
			if hubAway {
				e.pool = e.open()
				eventually(t, func() bool { return asked.Load() >= 1 }, 20*time.Second, 10*time.Millisecond)
			}
			require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "cancelRequested", Value: true}}))
			away.Store(false)
			if !hubAway {
				e.pool = e.open()
			}
			eventually(t, func() bool { return e.fresh().State == model.RunCleaned }, 60*time.Second, 50*time.Millisecond)
			eventually(t, func() bool { return !runs(info.AgentPID) }, 10*time.Second, 50*time.Millisecond)
		})
	}
}
