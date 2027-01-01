//go:build night

package runnercli

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/utc"
)

// tickAgent answers every message with what it was told and the state it leaves,
// and fails the turn that asks for it. A lost message leaves no echo.
var tickAgent = strings.NewReplacer(`      printf '%s\n' "$line" | sed 's/"type":"user"/`, `      case "$line" in *'lost tick'*) continue ;; esac
      printf '%s\n' "$line" | sed 's/"type":"user"/`, `        *'please finish'*)`, `        *'please fail'*) say '{"type":"result","subtype":"error_during_execution","is_error":true,"result":"broken"}' ;;
        *tick*) say '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"working"}]}}'; say '{"type":"result","subtype":"success","result":"did it <state>waits for DEMO-2</state>"}' ;;
        *'please finish'*)`).Replace(listeningAgent)

func startStaying(t *testing.T, before ...func(*sendEnv)) *sendEnv {
	t.Helper()
	return startSendEnv(t, tickAgent, true, append([]func(*sendEnv){func(e *sendEnv) {
		e.job = &model.OrchestratorJob{ProjectID: bson.NewObjectID(), ProjectKey: "DEMO", Rules: "the rules", Prompt: "hello, the first tick", Tick: &model.Tick{ID: e.run.ID, At: utc.Now()}}
		require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "orchestrator", Value: e.job}, {Key: "pipeline", Value: model.SessionPipeline}}))
	}}, before...)...)
}

func (e *sendEnv) ticks() *storage.SessionStore { return e.cmds.Store.(*storage.SessionStore) }

func (e *sendEnv) idles() *model.Tick {
	e.t.Helper()
	require.True(e.t, e.waitForHub(func() bool { return e.fresh().WaitsForTick() }, 20*time.Second), "the turn did not end: %s", e.log())
	return e.fresh().Orchestrator.Tick
}

func (e *sendEnv) tick(text string) (bson.ObjectID, error) {
	id := bson.NewObjectID()
	return id, e.ticks().NextTick(context.Background(), e.rn.TenantID, e.run.ID, &model.Tick{ID: id, At: utc.Now()}, text)
}

// Every message is a turn of the same agent, and what comes during one is refused
// and waits for the next.
func TestStay_TicksOfOneSession(t *testing.T) {
	t.Parallel()
	e := startStaying(t)
	first := e.idles()
	require.Equal(t, e.run.ID, first.ID)
	require.Contains(t, first.Answer, "<state>waits for DEMO-2</state>")
	require.Positive(t, first.To)
	require.Eventually(t, func() bool { return e.pool.active.Load() == 0 }, 5*time.Second, 20*time.Millisecond, "a waiting session takes no place")

	before := first.To
	for range 12 { // more than the outbox keeps
		id, err := e.tick("the next tick")
		require.NoError(t, err)
		_, err = e.tick("too early")
		require.ErrorIs(t, err, runner.ErrNotIdle)
		done := e.idles()
		require.Equal(t, id, done.ID)
		require.NotNil(t, done.TakenAt)
		require.GreaterOrEqual(t, done.From, before)
		require.Greater(t, done.To, done.From)
		before = done.To
	}
	require.Equal(t, 1, strings.Count(e.log(), "START "), "one agent")
	require.Equal(t, 12, e.messages("the next tick"))
	require.Zero(t, e.messages("too early"))

	require.NoError(t, e.ticks().FinishSession(t.Context(), e.rn.TenantID, e.run.ID, "", utc.Now()))
	_, err := e.tick("too late")
	require.ErrorIs(t, err, runner.ErrNotIdle)
	r := e.cleaned()
	require.Equal(t, model.RunCleaned, r.State)
	require.Zero(t, *r.ExitCode)
}

// The runner restarts while the session waits: the same agent takes the next tick. A hub that
// does not answer the restarted runner at first changes nothing once it confirms the lease.
func TestStay_TheRunnerRestarts(t *testing.T) {
	t.Parallel()
	for name, hubAway := range map[string]bool{"hub there": false, "hub away at first": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var away atomic.Bool
			var asked atomic.Int32
			e := startStaying(t, func(e *sendEnv) {
				e.reported = func(*proto.Report, string) bool {
					if away.Load() {
						asked.Add(1)
					}
					return away.Load()
				}
			})
			e.idles()
			session := e.fresh().SessionID
			require.NotEmpty(t, session)
			e.stop()
			away.Store(hubAway)
			e.pool = e.open()
			if hubAway {
				eventually(t, func() bool { return asked.Load() >= 3 }, 20*time.Second, 10*time.Millisecond)
				away.Store(false)
			}
			require.Eventually(t, func() bool { return e.pool.active.Load() == 0 }, 20*time.Second, 20*time.Millisecond)
			id, err := e.tick("the next tick")
			require.NoError(t, err)
			require.Equal(t, id, e.idles().ID)
			require.Equal(t, session, e.fresh().SessionID)
			require.Equal(t, 1, e.messages("the next tick"))
			require.Equal(t, 1, strings.Count(e.log(), "START "), "one agent")
		})
	}
	// While the lease is good a stale refusal takes nothing from its holder.
	t.Run("stale refusal of a good lease", func(t *testing.T) {
		t.Parallel()
		e := startStaying(t)
		e.idles()
		e.stop()
		held := e.fresh()
		other := *e.rn
		other.ID = bson.NewObjectID()
		ask := func(rn *model.Runner, epoch int64) error {
			_, err := e.cmds.Exchange(proto.WithLeaseEpoch(t.Context(), epoch), rn, held.ID.Hex(),
				&proto.CommandRequest{Op: proto.CommandIdle, Session: held.SessionID, Seq: 1})
			return err
		}
		require.ErrorIs(t, ask(e.rn, held.LeaseEpoch-1), runner.ErrStaleEpoch)
		require.ErrorIs(t, ask(&other, held.LeaseEpoch), runner.ErrRunNotFound)
		id, err := e.tick("the next tick") // waits for the holder
		require.NoError(t, err)
		require.Less(t, utc.Now().Sub(*held.LastBeatAt), model.ReadoptionTimeout)

		e.pool = e.open()
		require.Equal(t, id, e.idles().ID)
		require.Equal(t, held.SessionID, e.fresh().SessionID)
		require.Equal(t, held.LeaseEpoch, e.fresh().LeaseEpoch)
		require.Equal(t, 1, e.messages("the next tick"))
		require.Equal(t, 1, strings.Count(e.log(), "START "), "one agent")
	})
	// An expired lease never comes back: its epoch only goes up.
	t.Run("lease refused as stale", func(t *testing.T) {
		t.Parallel()
		e := startStaying(t)
		e.idles()
		e.stop()
		other := *e.rn
		other.ID = bson.NewObjectID()
		ask := func(rn *model.Runner) error { // while the lease is good
			r := e.fresh()
			_, err := e.cmds.Exchange(proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch), rn, r.ID.Hex(),
				&proto.CommandRequest{Op: proto.CommandIdle, Session: r.SessionID, Seq: 1})
			return err
		}
		require.ErrorIs(t, ask(&other), runner.ErrRunNotFound, "another runner holds nothing")
		require.NoError(t, ask(e.rn))
		_, err := e.tick("the next tick") // waits in the outbox when the lease expires
		require.NoError(t, err)
		held := e.fresh()
		require.NotNil(t, held.LastBeatAt)
		expired, err := e.runs.ExpireKeeper(t.Context(), held, held.LastBeatAt.Add(model.ReadoptionTimeout))
		require.NoError(t, err)
		require.True(t, expired)

		for restart := range 2 {
			refused := e.staled.Load()
			e.pool = e.open()
			eventually(t, func() bool { return e.staled.Load() > refused }, 20*time.Second, 10*time.Millisecond)
			require.Eventually(t, func() bool { return e.pool.active.Load() == 0 }, 5*time.Second, 20*time.Millisecond, "restart %d follows the run", restart)
			e.stop()
		}
		now := e.fresh()
		require.Equal(t, model.RunOffline, now.State)
		require.Greater(t, now.LeaseEpoch, held.LeaseEpoch)
		require.Equal(t, held.SessionID, now.SessionID)
		require.Zero(t, e.messages("the next tick"))
		require.Equal(t, 1, strings.Count(e.log(), "START "), "one agent")
	})
}

// The runner stops after the hub has the end of the turn and before it is told
// that the session waits.
func TestStay_ToldAfterARestart(t *testing.T) {
	t.Parallel()
	refuse := make(chan struct{})
	e := startStaying(t, func(e *sendEnv) {
		e.refuseIdle = refuse
	})
	require.True(t, e.waitForHub(func() bool { return e.stored("did it") }, 20*time.Second))
	e.stop()
	require.False(t, e.fresh().WaitsForTick())
	close(refuse)
	e.pool = e.open()
	e.idles()
}

func TestStay_AFailedTurnEndsTheSession(t *testing.T) {
	t.Parallel()
	e := startStaying(t)
	e.idles()
	_, err := e.tick("please fail")
	require.NoError(t, err)
	r := e.cleaned()
	require.NotZero(t, *r.ExitCode)
	require.False(t, r.WaitsForTick())
}

// A message of a person is a turn of its own: its end is not that of a tick.
func TestStay_AMessageOfAPersonIsNoTick(t *testing.T) {
	t.Parallel()
	e := startStaying(t)
	first := e.idles()
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	require.True(t, e.waitForHub(func() bool { return e.stored("finished") }, 20*time.Second))
	require.Equal(t, first.To, e.fresh().Orchestrator.Tick.To)
	id, err := e.tick("the next tick")
	require.NoError(t, err)
	require.Equal(t, id, e.idles().ID)
	call := func(seq int64) proto.CommandReply {
		r := e.fresh()
		reply, cerr := e.cmds.Exchange(proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch), e.rn, r.ID.Hex(), &proto.CommandRequest{Op: proto.CommandIdle, Session: r.SessionID, Seq: seq})
		require.NoError(t, cerr)
		return reply
	}
	require.False(t, call(1000).Grant, "that tick is over")
}
