//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/turnlimit"
)

// The first check comes a minute late, the stop is ignored, and the last check is late too.
func TestSilence_BothChecksLate(t *testing.T) {
	w := newTurn(t)
	assert.Zero(t, w.check(9*time.Minute+59*time.Second))
	assert.Equal(t, turnlimit.Did{Why: model.OrchestratorSilent}, w.check(10*time.Minute+59*time.Second))
	r := w.get()
	assert.True(t, r.CancelRequested && r.Live && r.Orchestrator.TimedOut && r.Orchestrator.Silent)

	assert.Zero(t, w.check(15*time.Minute+58*time.Second), "its computer has the whole five minutes")
	require.True(t, w.get().Live)
	require.Zero(t, w.revoke)

	require.True(t, w.check(16*time.Minute+59*time.Second).Closed)
	r = w.get()
	assert.False(t, r.Live)
	assert.Equal(t, model.RunFailed, r.State)
	assert.Equal(t, model.OrchestratorSilentNotEnded, r.Reason)
	assert.Equal(t, model.TokenRevoked, r.TokenState)
	assert.Equal(t, 1, w.revoke)
	assert.LessOrEqual(t, r.UpdatedAt.Sub(w.start), 17*time.Minute)

	next := *r // its place is free
	next.ID, next.State = bson.NewObjectID(), model.RunQueued
	require.NoError(t, w.runs.EnsureIndexes(w.ctx))
	require.NoError(t, w.runs.Create(w.ctx, &next))
}

func TestSilence_ARenewedLeaseIsNoSign(t *testing.T) {
	for name, first := range map[string]bool{"a later turn": false, "no first output": true} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			if first {
				w.set(bson.D{{Key: "createdAt", Value: w.start}, {Key: model.TickField + ".id", Value: w.id}}) // delivered, then nothing
			}
			require.NoError(t, w.beat(10*time.Minute-time.Second))
			assert.Zero(t, w.check(10*time.Minute-time.Second))
			require.NoError(t, w.beat(10*time.Minute))
			assert.Equal(t, model.OrchestratorSilent, w.check(10*time.Minute).Why)
			require.NoError(t, w.beat(12*time.Minute), "it goes on until it is closed")
			assert.True(t, w.check(15*time.Minute).Closed)
		})
	}
}

// Output and each half of a tool call give the turn ten minutes more.
func TestSilence_ASignOfLifeStartsTheTimeAgain(t *testing.T) {
	for _, kind := range model.SignsOfLife() {
		t.Run(kind, func(t *testing.T) {
			w := newTurn(t)
			w.set(bson.D{{Key: model.TickField + ".takenAt", Value: w.start.Add(-9 * time.Minute)}})
			require.NoError(t, w.publish(1, kind))
			assert.Zero(t, w.check(9*time.Minute+50*time.Second))
			assert.Equal(t, model.OrchestratorSilent, w.check(10*time.Minute+30*time.Second).Why)
		})
	}
	t.Run("another event", func(t *testing.T) {
		w := newTurn(t)
		w.set(bson.D{{Key: model.TickField + ".takenAt", Value: w.start.Add(-9 * time.Minute)}})
		require.NoError(t, w.publish(1, "other"))
		assert.Equal(t, model.OrchestratorSilent, w.check(time.Minute).Why)
	})
}

// The wake and the workflow read the run before either of them wrote.
func TestSilence_TwoChecksAtOnce(t *testing.T) {
	w := newTurn(t)
	both := func(at time.Duration) (did [2]turnlimit.Did) {
		seen := [2]*model.Run{w.get(), w.get()}
		limits := [2]*turnlimit.Limit{w.limit(at), w.limit(at)}
		var errs [2]error
		var mu sync.Mutex // for the count of the fixture
		var wg sync.WaitGroup
		for i := range 2 {
			limits[i].Tokens = nil
			limits[i].Announce = func(context.Context, *model.Run) {
				mu.Lock()
				defer mu.Unlock()
				w.told++
			}
			wg.Go(func() { did[i], errs[i] = limits[i].Check(w.ctx, seen[i]) })
		}
		wg.Wait()
		require.NoError(t, errs[0])
		require.NoError(t, errs[1])
		return did
	}
	asked := both(10 * time.Minute)
	assert.NotEqual(t, asked[0].Why, asked[1].Why, "one of them asked")
	first := w.get().Orchestrator.OverdueAt
	assert.Zero(t, w.check(12*time.Minute))
	assert.Equal(t, first, w.get().Orchestrator.OverdueAt, "the five minutes do not start anew")

	closed := both(15 * time.Minute)
	assert.NotEqual(t, closed[0].Closed, closed[1].Closed, "it closes once")
	assert.Equal(t, 2, w.told)
}

func TestSilence_TheOwnerStops(t *testing.T) {
	press := func(w *turn, at time.Duration) {
		ok, err := w.runs.StopLive(w.ctx, "t", w.id, w.start.Add(at))
		require.NoError(w.t, err)
		require.True(w.t, ok)
	}
	t.Run("before the silence is found", func(t *testing.T) {
		w := newTurn(t)
		seen := w.get()
		press(w, 9*time.Minute)
		assert.Zero(t, w.checkSeen(seen, 10*time.Minute))
		assert.Equal(t, model.OrchestratorStopIgnored, w.check(14*time.Minute).Why)
		assert.False(t, w.get().FailedByTime())
	})
	t.Run("after iamhero asked", func(t *testing.T) {
		w := newTurn(t)
		w.check(10 * time.Minute)
		press(w, 11*time.Minute)
		assert.Equal(t, turnlimit.Did{Why: model.OrchestratorStopIgnored, Closed: true}, w.check(15*time.Minute))
		assert.False(t, w.get().FailedByTime())
	})
	t.Run("between the read and the close", func(t *testing.T) {
		w := newTurn(t)
		w.check(10 * time.Minute)
		seen := w.get()
		press(w, 15*time.Minute)
		assert.Zero(t, w.checkSeen(seen, 15*time.Minute))
		assert.Equal(t, model.OrchestratorStopIgnored, w.check(15*time.Minute).Why)
	})
}

// The computer still thinks that it has the run.
func TestSilence_LateReportsChangeNothing(t *testing.T) {
	w := newTurn(t)
	w.check(10 * time.Minute)
	require.True(t, w.check(15*time.Minute).Closed)
	before := w.get()
	_, err := w.runs.ReportByRunner(w.ctx, before, *before.RunnerID, bson.D{{Key: "state", Value: model.RunCleaned}, {Key: "exitCode", Value: 0}})
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	require.ErrorIs(t, w.publish(1, "text"), runner.ErrRunNotFound)
	ok, err := w.runs.StopLive(w.ctx, "t", w.id, w.start.Add(16*time.Minute))
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, w.check(20*time.Minute))
	assert.Equal(t, before, w.get())
}
