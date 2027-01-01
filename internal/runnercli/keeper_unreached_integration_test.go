//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

func (e *sendEnv) keeperDir() (dir string, info keeper.Info) {
	e.t.Helper()
	dirs, err := filepath.Glob(filepath.Join(keeperBase(e.cfg.DataDir, e.run.ID.Hex()), "[0-9]*"))
	require.NoError(e.t, err)
	require.Len(e.t, dirs, 1)
	in, err := keeper.ReadInfo(dirs[0])
	require.NoError(e.t, err)
	return dirs[0], *in
}

func (e *sendEnv) stopByOwner() {
	e.t.Helper()
	require.True(e.t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
	_, err := e.runs.StopHostedTask(e.t.Context(), e.rn.TenantID, e.fresh().TaskID)
	require.NoError(e.t, err)
}

func runs(pid int) bool { return syscall.Kill(pid, 0) == nil }

// The keeper is stuck, so its agent cannot be ended. The owner is told, and
// does not get a conversation that the agent may still go on with.
func TestStopWhenTheKeeperDoesNotAnswer(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.beat = 200 * time.Millisecond })
	e.stop()
	_, info := e.keeperDir()
	freeze(t, info.KeeperPID)
	e.unresponsive.Store(true)
	e.pool = e.open()
	e.stopByOwner()
	eventually(t, func() bool { return e.fresh().State == model.RunExited }, 90*time.Second, 100*time.Millisecond)
	require.Contains(t, e.fresh().Reason, "may still run")
	e.settles() // whatever it does after the report is done
	require.True(t, runs(info.AgentPID))
	require.Equal(t, model.RunExited, e.fresh().State, "not cleaned")
	require.DirExists(t, filepath.Join(e.cfg.DataDir, "runs", e.run.ID.Hex()))
	require.NoDirExists(t, filepath.Join(e.cfg.DataDir, "handoffs", e.fresh().SessionID))
}

// The library asks again later with no time limit of its own. A Stop waits for
// that try, so it ends as the first one did.
func TestLaterTakeOverHasALimit(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent, true)
	e.stop()
	_, info := e.keeperDir()
	freeze(t, info.KeeperPID)
	e.unresponsive.Store(true)
	e.pool = e.open()
	run := e.run.ID.Hex()
	s, err := e.pool.hostOf(run).Get(e.fresh().SessionID)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { _, err := s.(agent.Keeper).TakeOver(context.Background()); done <- err }()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(10 * e.pool.waits(run).attach):
		require.Fail(t, "it still waits")
	}
}

// settles waits until nobody follows the session any more.
func (e *sendEnv) settles() {
	e.t.Helper()
	eventually(e.t, func() bool { _, busy := e.pool.busy.Load(e.run.ID.Hex()); return !busy }, 60*time.Second, 20*time.Millisecond)
}

// A stopped session whose keeper did not answer: its agent ends and its files go
// once the keeper answers again or is gone, whatever the hub made of the run.
func TestStoppedSessionEndsOnceItsKeeperAnswers(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ restart, failed, dies, down bool }{
		"at the next start":                         {restart: true},
		"at the next start, the run is closed":      {restart: true, failed: true},
		"while the runner goes on":                  {},
		"stopped while the runner was down":         {down: true},
		"while the runner goes on, run is closed":   {failed: true},
		"the keeper died meanwhile, run is closed":  {restart: true, failed: true, dies: true},
		"the keeper died while the runner goes on ": {dies: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.beat = 200 * time.Millisecond })
			e.stop()
			_, info := e.keeperDir()
			freeze(t, info.KeeperPID)
			e.unresponsive.Store(true)
			if !c.restart {
				e.stopAgain = 250 * time.Millisecond
			}
			if c.down {
				require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "cancelRequested", Value: true}}))
				e.pool = e.open()
			} else {
				e.pool = e.open()
				e.stopByOwner()
			}
			eventually(t, func() bool { return e.fresh().State == model.RunExited }, 90*time.Second, 100*time.Millisecond)
			require.Contains(t, e.fresh().Reason, "may still run")
			e.settles()
			if c.restart {
				e.stop()
			}
			if c.failed {
				require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "state", Value: model.RunFailed}, {Key: "live", Value: false}}))
			}
			require.True(t, runs(info.AgentPID))
			if c.dies {
				e.kill()
			} else {
				e.unresponsive.Store(false)
				require.Equal(t, normalKeeperWaits(), e.pool.waits(e.run.ID.Hex()))
				require.NoError(t, syscall.Kill(info.KeeperPID, syscall.SIGCONT))
			}
			if c.restart {
				e.pool = e.open()
			}
			eventually(t, func() bool { return !runs(info.AgentPID) }, 60*time.Second, 50*time.Millisecond)
			run := e.run.ID.Hex()
			eventually(t, func() bool { _, err := os.Stat(keeperBase(e.cfg.DataDir, run)); return os.IsNotExist(err) }, 60*time.Second, 50*time.Millisecond)
			_, err := e.pool.recordOf(run)
			require.Error(t, err)
			if c.failed {
				require.Equal(t, model.RunFailed, e.fresh().State)
				require.NoDirExists(t, filepath.Join(e.cfg.DataDir, "runs", run))
				return
			}
			eventually(t, func() bool { return e.fresh().State == model.RunCleaned }, 30*time.Second, 50*time.Millisecond)
			require.Equal(t, "Stopped by owner", e.fresh().Reason)
		})
	}
}

// The runner could not reach the keeper when it started, but the keeper is well
// again by the time the owner presses Stop: the agent ends.
func TestStopEndsAnAgentThatWasNotReached(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.beat = 200 * time.Millisecond })
	_, info := e.keeperDir()
	e.disconnect()()
	require.True(t, runs(info.AgentPID))
	e.stopByOwner()
	eventually(t, func() bool { return e.fresh().State == model.RunCleaned }, 60*time.Second, 100*time.Millisecond)
	require.Equal(t, "Stopped by owner", e.fresh().Reason)
	eventually(t, func() bool { return !runs(info.AgentPID) }, 10*time.Second, 50*time.Millisecond)
}

// After a reboot another program can have the keeper's pid. Nothing listens at
// the keeper's socket, so Stop cleans up as for any agent that is gone.
func TestStopWhenAnotherProgramHasTheKeepersPID(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.beat = 200 * time.Millisecond })
	e.stop()
	e.kill()
	dir, _ := e.keeperDir()
	dyingKeeper(t, dir, 1, false)
	e.pool = e.open()
	e.stopByOwner()
	eventually(t, func() bool { return e.fresh().State == model.RunCleaned }, 30*time.Second, 100*time.Millisecond)
	require.Equal(t, "Stopped by owner", e.fresh().Reason)
}
