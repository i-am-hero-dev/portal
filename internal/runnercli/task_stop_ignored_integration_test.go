//go:build night

package runnercli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/temporal"
	"iamhero.dev/pkg/utc"
)

// stubbornAgent reads nothing after its first message, ignores SIGTERM and
// keeps writing, so its session never looks silent.
var stubbornAgent = strings.Replace(listeningAgent, `"text":"working"}]}}' ;;`, `"text":"working"}]}}'
          trap '' TERM
          while :; do say '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"still busy"}]}}'; sleep 1; done ;;`, 1)

// check is one tick of the waiter's check of the run.
func (e *sendEnv) check() {
	e.t.Helper()
	var s testsuite.WorkflowTestSuite
	env := s.NewTestActivityEnvironment()
	a := temporal.NewActivities(e.runs, nil)
	env.RegisterActivity(a.Check)
	_, err := env.ExecuteActivity(a.Check, temporal.Input{TenantID: e.rn.TenantID, RunID: e.run.ID.Hex()})
	require.NoError(e.t, err)
}

const stuckWriteWait = time.Second

// stuckAgent is a session whose agent reads no more: one message fills the
// pipe to it and the next one gets stuck in the keeper.
func stuckAgent(t *testing.T) (e *sendEnv, info keeper.Info) {
	t.Helper()
	e = startSendEnv(t, stubbornAgent, true, func(e *sendEnv) {
		e.beat, e.stopAgain = 250*time.Millisecond, 250*time.Millisecond
		// This agent never drains its pipe. Keep real writes and signals, but
		// give only this session a short wait at each stage of shutdown.
		e.tune = func(sc *client.SessionConfig) {
			sc.Keeper.WriteTimeout = stuckWriteWait
			sc.Keeper.EOFTimeout = 250 * time.Millisecond
			sc.InterruptWait = 500 * time.Millisecond
			sc.ExitWait = 250 * time.Millisecond
			sc.TerminateGrace = 250 * time.Millisecond
		}
	})
	_, info = e.keeperDir()
	for range 8 {
		m := e.web(strings.Repeat("x", 16000))
		require.NoError(t, e.cmds.SendOnWeb(e.person(), m))
		// Once the write deadline has passed, a pending command in the
		// keeper is evidence of a blocked pipe. A slow hub alone is not.
		deadline := utc.Now().Add(stuckWriteWait)
		blocked := false
		require.True(t, e.waitForHub(func() bool {
			switch e.state(m.ID) {
			case proto.CommandDelivered:
				return true
			case proto.CommandSending:
				if utc.Now().After(deadline) {
					out, err := e.pool.hostOf(e.run.ID.Hex()).CommandOutcome(t.Context(), e.fresh().SessionID, m.ID)
					blocked = err == nil && out.State == agent.PendingCommand
				}
			}
			return blocked
		}, 20*time.Second), "no receipt or pending keeper write")
		if blocked {
			return e, info
		}
	}
	require.Fail(t, "the agent still takes input")
	return e, info
}

func (e *sendEnv) stopTask() {
	e.t.Helper()
	_, err := e.runs.StopHostedTask(e.t.Context(), e.rn.TenantID, e.fresh().TaskID)
	require.NoError(e.t, err)
}

// Advance the stored request past its deadline only after checking the
// pre-deadline state. The same activity as in production enforces it.
func (e *sendEnv) expireInterrupt() {
	e.t.Helper()
	at := utc.Now().Add(-model.InterruptLimit)
	require.NoError(e.t, e.runs.Set(e.t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: model.TaskStopAtField, Value: at}}))
	e.check()
}

// The agent stopped reading, so the keeper cannot hand it the interrupt. The
// process is ended once the limit has passed, although it still writes.
func TestTaskStopEndsASessionThatIgnoresTheInterrupt(t *testing.T) {
	t.Parallel()
	e, info := stuckAgent(t)
	e.stopTask()
	e.check()
	require.False(t, e.fresh().CancelRequested, "it has the whole limit")
	require.True(t, runs(info.AgentPID), "it did not end by itself")
	e.expireInterrupt()

	// Well before the owner would be told that it still runs.
	eventually(t, func() bool {
		e.check()
		r := e.fresh()
		require.NotEqual(t, model.RunOffline, r.State)
		if r.State == model.RunRunning {
			require.Less(t, utc.Now().Sub(*r.LastBeatAt), 20*time.Second, "the heartbeat goes on")
		}
		return r.State == model.RunCleaned
	}, 2*time.Minute, 250*time.Millisecond)
	require.True(t, e.fresh().CancelRequested)
	require.False(t, runs(info.AgentPID))
}

// The runner restarts while the interrupt still has time. The new process
// cannot take the session over, and it is ended and cleaned all the same.
func TestTaskStopEndsAStuckSessionAfterARestart(t *testing.T) {
	t.Parallel()
	e, info := stuckAgent(t)
	e.stopTask()
	e.stop()
	// A blocked write prevents replay of the journal.
	e.unresponsive.Store(true)
	e.pool = e.open()
	require.False(t, e.fresh().CancelRequested)
	e.expireInterrupt()
	eventually(t, func() bool { e.check(); return e.fresh().State == model.RunCleaned }, 2*time.Minute, 250*time.Millisecond)
	require.True(t, e.fresh().CancelRequested)
	// Its keeper serves ten minutes more, as after every session.
	require.False(t, runs(info.AgentPID))
	require.NoDirExists(t, keeperBase(e.cfg.DataDir, e.run.ID.Hex()))
	require.NoDirExists(t, filepath.Join(e.cfg.DataDir, "runs", e.run.ID.Hex()))
}

// obedientAgent ends its turn when it is interrupted, as Claude does.
var obedientAgent = strings.Replace(listeningAgent, `    *'"type":"user"'*)`, `    *'"subtype":"interrupt"'*)
      echo INTERRUPTED >> "$AGENT_LOG"
      rid=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      say "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"$rid\"}}"
      say '{"type":"result","subtype":"error_during_execution","is_error":true}' ;;
    *'"type":"user"'*)`, 1)

// A session that takes its interrupt ends by it, long before the limit, and is
// cleaned up although the hub takes no more commands for it.
func TestTaskStopTakenInTime(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, obedientAgent, true, func(e *sendEnv) { e.beat = time.Second })
	_, err := e.runs.StopHostedTask(t.Context(), e.rn.TenantID, e.fresh().TaskID)
	require.NoError(t, err)
	eventually(t, func() bool { e.check(); return e.fresh().State == model.RunCleaned }, model.InterruptLimit/2, 50*time.Millisecond)
	require.Contains(t, e.log(), "INTERRUPTED")
}
