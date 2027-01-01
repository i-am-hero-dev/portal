//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// lostAndLocked is a session that lost its agent, with its lock in our hands.
func lostAndLocked(t *testing.T, onLocked func()) (e *sendEnv, release func()) {
	t.Helper()
	e = startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		e.fastReopen = true
		e.onReopenLocked = onLocked
		notifyRetry(e)
	})
	e.kill()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
	lock, err := os.OpenFile(client.LockPath(filepath.Join(e.cfg.DataDir, "keeper-locks"), e.fresh().SessionID), os.O_RDWR, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	// The host has the lock while it waits for a Retry, which closes it first.
	require.NoError(t, e.pool.closeOwn(t.Context(), e.run.ID.Hex()))
	eventually(t, func() bool { return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }, 10*time.Second, 10*time.Millisecond)
	return e, func() { require.NoError(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)) }
}

// The runner starts while somebody else has the lock of a session whose agent
// still works. It cannot follow the session, so the owner is told and can
// press Retry; that takes the same agent over.
func TestRestartWhileTheSessionIsLocked(t *testing.T) {
	t.Parallel()
	e := newSendEnv(t)
	e.stop()
	lock, err := client.LockSession(filepath.Join(e.cfg.DataDir, "keeper-locks"), e.fresh().SessionID, "another process")
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Unlock() })
	e.pool = e.open()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 20*time.Second))
	require.NoError(t, lock.Unlock())
	press := e.web("")
	require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
	e.executed(press.ID)
	require.Equal(t, 1, strings.Count(e.log(), "START "), "the agent went on")
	e.finishes()
}

// A program that another part of the runner starts may keep the session's lock
// for a moment after its host closed. The retry waits for it.
func TestRetryWaitsForTheSessionLock(t *testing.T) {
	parallelKeeper(t)
	// Only the first conflict needs a handshake. Further attempts must
	// never wait for a second receiver, even if the lock is still held.
	blocked, unlocked := make(chan struct{}), make(chan struct{})
	e, release := lostAndLocked(t, sync.OnceFunc(func() {
		close(blocked)
		select {
		case <-unlocked:
		case <-t.Context().Done():
		}
	}))
	press := e.web("")
	e.retryOnWeb(press)
	select {
	case <-blocked:
		require.Equal(t, proto.CommandSending, e.state(press.ID))
		release()
		close(unlocked)
	case <-time.After(20 * time.Second):
		t.Fatal("retry did not encounter the session lock")
	}
	e.executed(press.ID)
	require.Equal(t, 1, e.messages(selfCheck), "the agent is started once")
	e.finishes()
}

// Somebody else keeps the lock: this retry fails, nothing is started, and the
// session waits for the next one.
func TestRetryAgainAfterALockedOne(t *testing.T) {
	parallelKeeper(t)
	e, release := lostAndLocked(t, nil)
	press := e.web("")
	e.retryOnWeb(press)
	require.True(t, e.waitForHub(func() bool { return e.state(press.ID) == proto.CommandFailed }, 30*time.Second))
	require.Zero(t, e.messages(selfCheck))
	require.Equal(t, model.KeeperLost, e.fresh().KeeperIssue)
	release()
	press = e.web("")
	e.retryOnWeb(press)
	e.executed(press.ID)
	require.Equal(t, 1, e.messages(selfCheck))
	e.finishes()
}
