//go:build night

package runnercli

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// dyingKeeper puts another process in the place of the killed keeper: it looks
// alive, takes a connection and ends it without an answer. After hangUps
// connections it is gone for good, or with silent takes the next ones and never
// answers; with 0 hangUps it goes on until the returned func is called.
func dyingKeeper(t *testing.T, dir string, hangUps int, silent bool) func() {
	t.Helper()
	info, err := keeper.ReadInfo(dir)
	require.NoError(t, err)
	alive := exec.Command("sleep", "300") //nolint:gosec // a process that only has to exist
	require.NoError(t, alive.Start())
	go func() { _ = alive.Wait() }()
	t.Cleanup(func() {
		_ = os.Remove(filepath.Join(dir, "keeper.json")) // the pid is free after this: nobody may kill it again
		_ = alive.Process.Kill()
	})
	info.KeeperPID, info.AgentPID = alive.Process.Pid, 0
	raw, err := json.Marshal(info)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keeper.json"), raw, 0o600))
	sock := filepath.Join(dir, "sock")
	require.NoError(t, os.Remove(sock))
	ln, err := net.Listen("unix", sock) //nolint:noctx // closed below
	require.NoError(t, err)
	gone := func() { _ = ln.Close() }
	t.Cleanup(gone)
	go func() {
		defer gone()
		var open []net.Conn
		defer func() {
			for _, c := range open {
				_ = c.Close()
			}
		}()
		for n := 0; silent || hangUps == 0 || n < hangUps; n++ {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if silent && n >= hangUps {
				open = append(open, c)
				continue
			}
			_ = c.Close()
		}
	}()
	return gone
}

// The runner starts while a keeper is dying: the keeper takes the connection
// and ends without an answer. The agent never said a word, so nothing else
// tells of the loss. The owner sees the session as lost, and Retry works.
func TestRestartWhileTheKeeperDies(t *testing.T) {
	t.Parallel()
	for name, dying := range map[string]struct {
		hangUps int
		silent  bool
	}{
		"gone after one connection": {hangUps: 1},
		"hangs up every time":       {},
		"hangs up, then is silent":  {hangUps: 1, silent: true},
		"never answers":             {silent: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startSendEnv(t, silentAgent, false)
			e.stop()
			e.kill()
			dirs, err := filepath.Glob(filepath.Join(keeperBase(e.cfg.DataDir, e.run.ID.Hex()), "[0-9]*"))
			require.NoError(t, err)
			require.Len(t, dirs, 1)
			gone := dyingKeeper(t, dirs[0], dying.hangUps, dying.silent)
			e.unresponsive.Store(dying.silent)
			e.pool = e.open()
			eventually(t, func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second, 50*time.Millisecond)
			gone()
			press := e.web("")
			require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			e.executed(press.ID)
			e.finishes()
		})
	}
}

// The keeper is well and only one connection breaks, in the middle of a turn.
// The runner reaches it with the next one: nothing is lost, the agent runs on
// and takes messages without a Retry.
func TestRestartWhenOneAttachBreaks(t *testing.T) {
	t.Parallel()
	e := newSendEnv(t)
	e.stop()
	dirs, err := filepath.Glob(filepath.Join(keeperBase(e.cfg.DataDir, e.run.ID.Hex()), "[0-9]*"))
	require.NoError(t, err)
	require.Len(t, dirs, 1)
	broken := breakOneAttach(t, filepath.Join(dirs[0], "sock"))
	e.pool = e.open()
	select {
	case err = <-broken:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the runner did not connect")
	}
	press := e.web("one more thing")
	require.NoError(t, e.cmds.SendOnWeb(e.person(), press))
	e.executed(press.ID)
	require.Empty(t, e.fresh().KeeperIssue)
	require.Equal(t, 1, strings.Count(e.log(), "START "), "the agent went on")
	e.finishes()
	require.Zero(t, e.messages(selfCheck))
}

// breakOneAttach takes the next connection in the keeper's place and ends it
// without an answer. Before that it puts the keeper's own socket back. The
// channel tells when it is done.
func breakOneAttach(t *testing.T, sock string) <-chan error {
	t.Helper()
	require.NoError(t, os.Rename(sock, sock+".real"))
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	require.NoError(t, err)
	ln.SetUnlinkOnClose(false) // the keeper's socket is at this path by then
	t.Cleanup(func() { _ = ln.Close() })
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			err = errors.Join(os.Rename(sock+".real", sock), c.Close())
		}
		done <- err
	}()
	return done
}

// One keeper is stuck: it takes connections and never answers. The runner starts all the
// same and follows the other session. A Retry of the stuck one fails while its
// keeper is there: a second agent beside the first must not start.
func TestRestartWhenOneKeeperNeverAnswers(t *testing.T) {
	parallelKeeper(t)
	e := startSendEnv(t, listeningAgent, true, notifyRetry)
	healthy := e.secondSession()
	e.stop()
	dirs, err := filepath.Glob(filepath.Join(keeperBase(e.cfg.DataDir, e.run.ID.Hex()), "[0-9]*"))
	require.NoError(t, err)
	require.Len(t, dirs, 1)
	info, err := keeper.ReadInfo(dirs[0])
	require.NoError(t, err)
	freeze(t, info.KeeperPID) // stopped, its socket still takes connections
	e.unresponsive.Store(true)
	e.pool = e.open()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))

	last := e.web("please finish")
	last.Run = healthy.Hex()
	require.Equal(t, normalKeeperWaits(), e.pool.waits(last.Run), "the healthy keeper keeps its full timeout")
	require.NoError(t, e.cmds.SendOnWeb(e.person(), last))
	require.True(t, e.waitForHub(func() bool {
		r, err := e.runs.Get(t.Context(), e.rn.TenantID, healthy)
		return err == nil && r.State == model.RunCleaned && r.KeeperIssue == ""
	}, 30*time.Second))

	starts := strings.Count(e.log(), "START ")
	press := e.web("")
	e.retryOnWeb(press)
	require.True(t, e.waitForHub(func() bool { return e.state(press.ID) == proto.CommandFailed }, 30*time.Second))
	require.Equal(t, starts, strings.Count(e.log(), "START "))
	e.kill()
	press = e.web("")
	e.retryOnWeb(press)
	e.executed(press.ID)
	e.finishes()
}

// secondSession starts one more session on the same runner.
func (e *sendEnv) secondSession() bson.ObjectID {
	e.t.Helper()
	now := utc.Now()
	r := &model.Run{ID: bson.NewObjectID(), RunnerID: &e.rn.ID, TenantID: e.rn.TenantID, OwnerID: e.rn.OwnerID, KeeperSession: true, SessionID: newUUID(), LeaseEpoch: e.run.LeaseEpoch, LastBeatAt: &now, State: model.RunRunning, Title: "second", Mode: model.ModeAuto}
	require.NoError(e.t, e.runs.Create(e.t.Context(), r))
	work := filepath.Join(e.cfg.DataDir, "runs", r.ID.Hex())
	require.NoError(e.t, os.MkdirAll(work, 0o700))
	first := &proto.Run{ID: r.ID.Hex(), LeaseEpoch: r.LeaseEpoch, Title: r.Title, MCPToken: "planted-second-token-4711"}
	spec, sc, err := e.prepare(first, r.SessionID, work)
	require.NoError(e.t, err)
	e.t.Cleanup(func() { e.killRun(r.ID.Hex()) })
	require.NoError(e.t, e.pool.startSession(proto.WithLeaseEpoch(e.t.Context(), r.LeaseEpoch), first, &spec, &sc))
	require.True(e.t, e.waitForHub(func() bool { return e.messages("second") == 1 }, 20*time.Second))
	return r.ID
}
