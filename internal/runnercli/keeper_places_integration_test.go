//go:build night

package runnercli

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// onePlace is a runner that may do one run at a time.
func onePlace(e *sendEnv) {
	e.others = &atomic.Int32{}
	require.NoError(e.t, e.runs.Set(e.t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "createdAt", Value: utc.Now()}}))
}

// Another run took the place of a waiting session: its next message waits for a
// place, and gets it before new work does.
func TestStay_ATickNeedsAPlace(t *testing.T) {
	t.Parallel()
	e := startStaying(t, onePlace)
	e.idles()
	require.Eventually(t, func() bool { return e.pool.active.Load() == 0 }, 5*time.Second, 20*time.Millisecond)
	e.others.Store(1)
	id, err := e.tick("the next tick")
	require.NoError(t, err)
	time.Sleep(10 * testPoll)
	require.Zero(t, e.messages("the next tick"), "the runner is full")
	require.Zero(t, e.pool.active.Load())
	require.NotNil(t, e.fresh().Orchestrator.Tick.FullAt, "the hub knows why it is late")

	e.others.Store(0)
	require.False(t, mayLease(e.pool), "the session comes first")
	require.Equal(t, id, e.idles().ID)
	require.Eventually(t, func() bool { return mayLease(e.pool) }, 5*time.Second, 20*time.Millisecond, "it gives the place back")

	id, err = e.tick("one more tick")
	require.NoError(t, err)
	time.Sleep(10 * testPoll)
	require.Zero(t, e.messages("one more tick"), "the open request for work may bring a run")
	e.pool.endLease()
	require.Equal(t, id, e.idles().ID)
	require.Equal(t, 1, e.messages("one more tick"))
}

// The message of a tick is lost while the agent answers a person. The end of that
// answer is not the end of the tick.
func TestStay_ALostTickIsNotEnded(t *testing.T) {
	t.Parallel()
	e := startStaying(t)
	first := e.idles()
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("look around")))
	require.True(t, e.waitForHub(func() bool { return e.stored("look around") }, 20*time.Second))
	_, err := e.tick("a lost tick")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return e.messages("a lost tick") == 1 }, 10*time.Second, 20*time.Millisecond)
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	require.True(t, e.waitForHub(func() bool { return e.stored("finished") }, 20*time.Second))
	time.Sleep(10 * testPoll)
	tick := e.fresh().Orchestrator.Tick
	require.NotEqual(t, first.ID, tick.ID)
	require.Nil(t, tick.EndedAt)
}

// The same when the runner restarts while the session waits.
func TestStay_ATickNeedsAPlaceAfterARestart(t *testing.T) {
	t.Parallel()
	e := startStaying(t, onePlace)
	e.idles()
	e.stop()
	e.others.Store(1)
	id, err := e.tick("the next tick")
	require.NoError(t, err)
	e.pool = e.open()
	require.True(t, e.waitForHub(func() bool { return e.fresh().Orchestrator.Tick.FullAt != nil }, 20*time.Second))
	time.Sleep(10 * testPoll)
	require.Zero(t, e.messages("the next tick"))
	e.others.Store(0)
	require.Equal(t, id, e.idles().ID)
}

// The runner restarts after it handed over the message of a person and before the
// agent echoed it. The tick behind that message still needs a place.
func TestStay_ATickBehindADeliveredMessageNeedsAPlace(t *testing.T) {
	t.Parallel()
	e := startStaying(t, onePlace)
	e.idles()
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("not echoed: a lost tick")))
	state := func() string {
		sent, _, err := e.cmds.Store.SentCommands(t.Context(), e.fresh())
		require.NoError(t, err)
		require.Len(t, sent, 1)
		return sent[0].State
	}
	require.True(t, e.waitForHub(func() bool { return state() == proto.CommandDelivered }, 20*time.Second))
	e.stop()
	e.others.Store(1)
	id, err := e.tick("the next tick")
	require.NoError(t, err)
	e.pool = e.open()
	require.True(t, e.waitForHub(func() bool { return e.fresh().Orchestrator.Tick.FullAt != nil }, 20*time.Second), "the hub hears that no place is free")
	time.Sleep(10 * testPoll)
	require.Zero(t, e.messages("the next tick"), "the runner is full")
	require.Zero(t, e.pool.active.Load())
	require.Equal(t, proto.CommandDelivered, state())
	e.others.Store(0)
	require.Equal(t, id, e.idles().ID, "the message without an echo does not hold the tick back")
	require.Equal(t, 1, e.messages("not echoed"), "it is not sent again")
	require.Equal(t, 1, e.messages("the next tick"))
}

// The agent is lost while its session asks for a place: new runs do not wait for the
// person who is to retry it.
func TestStay_ALostSessionAsksForNoPlace(t *testing.T) {
	t.Parallel()
	e := startStaying(t, onePlace)
	e.idles()
	require.Eventually(t, func() bool { return e.pool.active.Load() == 0 }, 5*time.Second, 20*time.Millisecond)
	e.others.Store(1)
	_, err := e.tick("the next tick")
	require.NoError(t, err)
	asks := func() int {
		e.pool.places.mu.Lock()
		defer e.pool.places.mu.Unlock()
		return len(e.pool.places.asking)
	}
	require.Eventually(t, func() bool { return asks() == 1 }, 10*time.Second, 20*time.Millisecond)
	e.kill()
	require.Eventually(t, func() bool { return asks() == 0 }, 20*time.Second, 20*time.Millisecond)
	require.Zero(t, e.messages("the next tick"))
}
