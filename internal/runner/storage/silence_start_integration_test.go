//go:build integration

package storage_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/temporal"
)

// The run went back to preparing, or its agent started again, after it was seen as silent.
func TestStopOverdue_NotAfterANewStart(t *testing.T) {
	for name, since := range map[string]func(w *turn) bson.D{
		"preparing": func(*turn) bson.D { return bson.D{{Key: "state", Value: model.RunPreparing}} },
		"started": func(w *turn) bson.D {
			return bson.D{{Key: model.RunningAtField, Value: w.start.Add(9 * time.Minute)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			seen := w.get()
			w.set(since(w))
			assert.Zero(t, w.checkSeen(seen, 10*time.Minute))
			assert.False(t, w.get().CancelRequested)
		})
	}
}

func TestFailLive_TheReasonIsTheStoredStop(t *testing.T) {
	const lost = "its runner lost contact with the agent"
	fail := func(w *turn) string {
		ok, err := w.runs.FailLive(w.ctx, "t", w.id, lost, w.start.Add(12*time.Minute))
		require.NoError(t, err)
		require.True(t, ok)
		r := w.get()
		assert.Equal(t, model.RunFailed, r.State)
		assert.False(t, r.Live)
		return r.Reason
	}
	t.Run("no stop", func(t *testing.T) { assert.Equal(t, lost, fail(newTurn(t))) })
	t.Run("silence stored since", func(t *testing.T) {
		w := newTurn(t)
		w.check(10 * time.Minute)
		assert.Equal(t, model.OrchestratorSilent+"; "+lost, fail(w))
	})
	t.Run("the owner stopped since", func(t *testing.T) {
		w := newTurn(t)
		w.check(10 * time.Minute)
		ok, err := w.runs.StopLive(w.ctx, "t", w.id, w.start.Add(11*time.Minute))
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, lost, fail(w))
	})
	t.Run("already over", func(t *testing.T) {
		w := newTurn(t)
		fail(w)
		ok, err := w.runs.FailLive(w.ctx, "t", w.id, "another", w.start.Add(13*time.Minute))
		require.NoError(t, err)
		assert.False(t, ok)
		assert.Equal(t, lost, w.get().Reason)
	})
}

func TestFailLive_ACleanupTimeoutKeepsTheSilence(t *testing.T) {
	const late = "the runner did not report cleanup within 2 minutes"
	named := model.OrchestratorSilent + "; " + late
	for name, c := range map[string]struct {
		report bson.D // what the runner wrote after the stop
		want   string
	}{
		"no exit code":             {nil, named},
		"killed, no reason stored": {bson.D{{Key: "exitCode", Value: 1}}, named},
		"the reason names it":      {bson.D{{Key: "exitCode", Value: 1}, {Key: "reason", Value: model.OrchestratorSilent}}, named},
		"another reason stored":    {bson.D{{Key: "exitCode", Value: 1}, {Key: "reason", Value: "boom"}}, model.OrchestratorSilent + "; boom; " + late},
		"ended well":               {bson.D{{Key: "exitCode", Value: 0}}, late},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurn(t)
			w.check(10 * time.Minute)
			w.set(append(bson.D{{Key: "state", Value: model.RunExited}}, c.report...))
			r := w.get()
			at := r.LastBeatAt.Add(model.OrchestratorCleanup + time.Second)
			why := temporal.Overdue(r, at)
			require.NotEmpty(t, why)
			ok, err := w.runs.FailLive(w.ctx, "t", w.id, why, at)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, strings.ReplaceAll(c.want, "2 minutes", fmt.Sprintf("%d minutes", int(model.OrchestratorCleanup.Minutes()))), w.get().Reason)
		})
	}
}
