//go:build night

package runnercli

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Lose the lease confirmations while Retry opens the replacement host.
// The runner must still follow the session when the hub answers again.
func failedReopen(t *testing.T) *sendEnv {
	t.Helper()

	var away atomic.Bool
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		// The lost report is visible in Mongo before the runner has its
		// acknowledgement. Only drop confirmations after Retry has its grant.
		e.relaunching = sync.OnceFunc(func() { away.Store(true) })
		e.fastReopen = true
		e.beat = testPoll
		notifyRetry(e)
		e.reported = func(*proto.Report, string) bool { return away.Load() }
	})
	e.kill()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
	press := e.web("")
	e.retryOnWeb(press)
	require.True(t, e.waitForHub(func() bool { return e.state(press.ID) == proto.CommandFailed }, 40*time.Second))

	require.True(t, away.Swap(false), "Retry failed before the hub received relaunch")
	require.Zero(t, e.messages(selfCheck))
	return e
}

func TestRetryAgainAfterTheHubWasAway(t *testing.T) {
	parallelKeeper(t)
	e := failedReopen(t)
	press := e.web("")
	e.retryOnWeb(press)
	e.executed(press.ID)
	require.Equal(t, 1, e.messages(selfCheck))
	e.finishes()
}

func TestStopAfterTheHubWasAway(t *testing.T) {
	parallelKeeper(t)
	e := failedReopen(t)
	e.stopByOwner()
	require.True(t, e.waitForHub(func() bool { return e.fresh().State == model.RunCleaned }, 30*time.Second))
	require.Zero(t, e.messages(selfCheck))
}
