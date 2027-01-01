//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// Something happens between the check's read of the run and its stop.
func TestStopOverdue_ASignOfLifeVoidsTheCheck(t *testing.T) {
	for name, c := range map[string]struct {
		then  func(w *turn)
		stops bool
	}{
		"nothing":        {func(*turn) {}, true},
		"a heartbeat":    {func(w *turn) { require.NoError(w.t, w.beat(10*time.Minute)) }, true},
		"output":         {func(w *turn) { require.NoError(w.t, w.publish(1, "text")) }, false},
		"a tool call":    {func(w *turn) { require.NoError(w.t, w.publish(1, "tool_use")) }, false},
		"its turn ended": {func(w *turn) { w.set(bson.D{{Key: model.TickEndedAtField, Value: w.start}}) }, false},
		"the next turn":  {func(w *turn) { w.set(bson.D{{Key: model.TickField + ".id", Value: bson.NewObjectID()}}) }, false},
		"a new receipt":  {func(w *turn) { w.set(bson.D{{Key: model.TickField + ".takenAt", Value: w.start.Add(time.Minute)}}) }, false},
		"another lease":  {func(w *turn) { w.set(bson.D{{Key: model.LeasedAtField, Value: w.start.Add(time.Minute)}}) }, false},
		"asked to end":   {func(w *turn) { w.set(bson.D{{Key: model.FinishAtField, Value: w.start}}) }, false},
		"a usage limit": {func(w *turn) {
			w.set(bson.D{{Key: model.LimitField, Value: model.LimitWait{At: w.start, Until: w.start.Add(time.Hour)}}})
		}, false},
		"its agent ended": {func(w *turn) { w.set(bson.D{{Key: "state", Value: model.RunExited}}) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			seen, now := w.get(), w.start.Add(10*time.Minute)
			require.True(t, seen.Silent(now))
			c.then(w)
			stopped, err := w.runs.StopOverdue(w.ctx, seen, now)
			require.NoError(t, err)
			assert.Equal(t, c.stops, stopped)
			assert.Equal(t, c.stops, w.get().CancelRequested)
		})
	}
}

// A usage limit that is over, or came again, between the read and the stop.
func TestStopOverdue_AfterAUsageLimit(t *testing.T) {
	for name, again := range map[string]bool{"it works again": false, "the next limit": true} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			ended := w.start.Add(5 * time.Minute)
			w.set(bson.D{{Key: model.LimitField, Value: model.LimitWait{At: w.start, Until: ended, EndedAt: &ended}}})
			assert.Zero(t, w.check(14*time.Minute), "from the end of the wait")
			seen, now := w.get(), w.start.Add(15*time.Minute)
			if again {
				w.set(bson.D{{Key: model.LimitField, Value: model.LimitWait{At: now, Until: now.Add(time.Hour)}}})
			}
			stopped, err := w.runs.StopOverdue(w.ctx, seen, now)
			require.NoError(t, err)
			assert.Equal(t, !again, stopped)
		})
	}
}

// The hub took a batch and did not publish it yet, or never will before its next start.
func TestStopOverdue_AnUnpublishedBatch(t *testing.T) {
	for name, c := range map[string]struct {
		ago   time.Duration
		kind  string
		stops bool
	}{
		"output of a moment ago":     {time.Second, "text", false},
		"output of nine minutes ago": {9 * time.Minute, "tool_result", false},
		"a slot left by a crash":     {11 * time.Minute, "text", true},
		"no sign of life in it":      {time.Second, "other", true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			now := w.start.Add(10 * time.Minute)
			w.set(bson.D{{Key: "pendingEvents", Value: bson.M{"_id": bson.NewObjectIDFromTimestamp(now.Add(-c.ago)), "events": bson.A{bson.M{"kind": c.kind}}}}})
			stopped, err := w.runs.StopOverdue(w.ctx, w.get(), now)
			require.NoError(t, err)
			assert.Equal(t, c.stops, stopped)
		})
	}
}

func TestCloseOverdue_AFinishedTurnWins(t *testing.T) {
	for name, then := range map[string]bson.D{
		"it is over":            {{Key: "state", Value: model.RunCleaned}, {Key: "exitCode", Value: 0}, {Key: "live", Value: false}},
		"its agent ended well":  {{Key: "state", Value: model.RunExited}, {Key: "exitCode", Value: 0}},
		"another stop replaced": {{Key: model.OverdueAtField, Value: utc.Now()}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			w.check(10 * time.Minute)
			seen := w.get()
			w.set(then)
			before := w.get()
			assert.Zero(t, w.checkSeen(seen, 15*time.Minute))
			after := w.get()
			assert.Equal(t, []any{before.State, before.Live, before.Reason}, []any{after.State, after.Live, after.Reason})
		})
	}
}

// Its agent is dead and only the clean-up is missing: the place does not wait longer.
func TestCloseOverdue_ExitedWithoutACleanup(t *testing.T) {
	for code, closes := range map[int]bool{-1: true, 0: false} {
		w := newTurn(t)
		w.check(10 * time.Minute)
		w.set(bson.D{{Key: "state", Value: model.RunExited}, {Key: "exitCode", Value: code}, {Key: "reason", Value: model.OrchestratorSilent}})
		assert.Equal(t, closes, w.check(15*time.Minute).Closed)
		assert.Equal(t, !closes, w.get().Live)
	}
}

// The runner sends its journal again after a lost answer.
func TestPublish_AReplayIsNoSignOfLife(t *testing.T) {
	w := newTurn(t)
	rows := []model.SessionEvent{{Key: "h:1", Seq: 1, Kind: "text", Payload: "{}"}}
	send := func() {
		_, err := w.events.Publish(w.ctx, w.get(), rows, model.SessionRange{First: 1, Last: 1})
		require.NoError(t, err)
	}
	send()
	old := w.start.Add(-9 * time.Minute)
	w.set(bson.D{{Key: model.ActedAtField, Value: old}, {Key: model.TickField + ".takenAt", Value: old}})
	send()
	assert.True(t, old.Equal(*w.get().Hosted.ActedAt))
	assert.Equal(t, model.OrchestratorSilent, w.check(time.Minute).Why)
}

func TestLease_StoresItsTime(t *testing.T) {
	w := newTurn(t)
	w.set(bson.D{{Key: "state", Value: model.RunQueued}, {Key: model.LeasedAtField, Value: nil}})
	at := w.start.Add(time.Minute)
	r, err := w.runs.Lease(w.ctx, "t", w.id, bson.NewObjectID(), "mac", 0, at)
	require.NoError(t, err)
	assert.True(t, at.Equal(*r.LeasedAt))
}
