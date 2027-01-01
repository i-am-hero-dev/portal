//go:build night

package runnercli

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A session that told the hub about its end is always cleaned up, whether its
// agent finished or a person stopped it while it was held: also when a
// heartbeat reads the new state before the answer is back, and when the
// answer is lost.
func TestSessionEnd_IsAlwaysCleaned(t *testing.T) {
	t.Parallel()
	ends := map[string]func(*sendEnv){
		"finished": func(e *sendEnv) {
			require.NoError(e.t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
		},
		"stopped while held": func(e *sendEnv) {
			e.kill()
			eventually(e.t, func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second, 50*time.Millisecond)
			require.NoError(e.t, e.runs.Set(e.t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "cancelRequested", Value: true}}))
		},
	}
	for name, end := range ends {
		t.Run(name+", a heartbeat reads it first", func(t *testing.T) {
			t.Parallel()
			var beats atomic.Int32 // that were told "exited"
			var lost atomic.Int32
			// The heartbeat gets its turn only once every try of the end is over,
			// so all their answers are lost until it was told of the end twice.
			endsCleaned(t, end, func(sent *proto.Report, state string) bool {
				if sent.State == model.RunPreparing && state == model.RunExited {
					beats.Add(1)
				}
				if sent.State != model.RunExited || beats.Load() >= 2 {
					return false
				}
				lost.Add(1)
				return true
			})
			require.Positive(t, lost.Load())
			require.GreaterOrEqual(t, beats.Load(), int32(2), "the heartbeat goes on after it read the end")
		})
		t.Run(name+", the answer is lost", func(t *testing.T) {
			t.Parallel()
			var lost atomic.Bool
			endsCleaned(t, end, func(sent *proto.Report, _ string) bool {
				return sent.State == model.RunExited && lost.CompareAndSwap(false, true)
			})
			require.True(t, lost.Load())
		})
	}
}

// The first stop reports an error, here that of an agent that ends with a code
// of its own; for a box it is Docker that does not answer in time. The turn was
// finished, so the run ends as any other.
func TestSessionEnd_AFailedStopIsTriedAgain(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent+"exit 3\n", true, func(e *sendEnv) { e.beat = 200 * time.Millisecond })
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	eventually(t, func() bool { return e.fresh().State == model.RunCleaned }, 20*time.Second, 50*time.Millisecond)
	require.False(t, model.IsLive(e.fresh().State))
	require.NoFileExists(t, filepath.Join(e.cfg.DataDir, "keeper-registry", e.fresh().SessionID+".json"))
}

func endsCleaned(t *testing.T, end func(*sendEnv), reported func(*proto.Report, string) bool) {
	t.Helper()
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		e.beat, e.reported = 200*time.Millisecond, reported
	})
	end(e)
	eventually(t, func() bool { return e.fresh().State == model.RunCleaned }, 20*time.Second, 50*time.Millisecond)
	require.NoDirExists(t, filepath.Join(e.cfg.DataDir, "runs", e.run.ID.Hex()))
	require.NoFileExists(t, filepath.Join(e.cfg.DataDir, "keeper-registry", e.fresh().SessionID+".json"))
}
