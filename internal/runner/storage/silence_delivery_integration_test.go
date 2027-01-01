//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// firstTurn is a session whose first message the runner has asked for and not yet confirmed.
func firstTurn(t *testing.T) *turn {
	t.Helper()
	w := newTurn(t)
	w.set(bson.D{{Key: model.TickField + ".id", Value: w.id}, {Key: model.TickField + ".takenAt", Value: nil}, {Key: "createdAt", Value: w.start}, {Key: "sessionID", Value: "s1"}})
	w.command(proto.CommandRequest{Op: proto.CommandOpen, Keeper: "k"})
	w.command(proto.CommandRequest{Op: proto.CommandNext})
	return w
}

func (w *turn) command(q proto.CommandRequest) {
	w.t.Helper()
	_, err := w.events.Commands(w.ctx, w.get(), &q)
	require.NoError(w.t, err)
}

func (w *turn) receipt(state string) {
	w.command(proto.CommandRequest{Op: proto.CommandReceipt, ID: w.id.Hex(), Keeper: "k", State: state})
}

// The receipts are stamped by the hub's clock, so the checks count from what is stored.
func TestSilence_TheFirstTurnCountsFromItsDelivery(t *testing.T) {
	stored := func(w *turn, at *time.Time) time.Duration {
		require.NotNil(w.t, at)
		return at.Sub(w.start)
	}
	t.Run("delivered late, heartbeats go on", func(t *testing.T) {
		w := firstTurn(t)
		require.NoError(t, w.beat(10*time.Minute))
		assert.Empty(t, w.check(10*time.Minute).Why)
		w.receipt(proto.CommandDelivered)
		from := stored(w, w.get().Orchestrator.Tick.TakenAt)
		assert.Empty(t, w.check(from+model.OrchestratorSilence-time.Second).Why)
		assert.Equal(t, model.OrchestratorSilent, w.check(from+model.OrchestratorSilence).Why)
	})
	for _, state := range []string{proto.CommandUncertain, proto.CommandFailed} {
		t.Run("given up as "+state, func(t *testing.T) {
			w := firstTurn(t)
			w.receipt(state)
			from := stored(w, w.get().Orchestrator.Tick.LostAt)
			assert.Empty(t, w.check(from+model.OrchestratorSilence-time.Second).Why)
			assert.Equal(t, model.OrchestratorSilent, w.check(from+model.OrchestratorSilence).Why)
		})
	}
	t.Run("never settled", func(t *testing.T) {
		w := firstTurn(t)
		assert.Empty(t, w.check(model.OrchestratorTime-time.Second).Why)
		assert.Equal(t, model.OrchestratorTimedOut, w.check(model.OrchestratorTime).Why)
	})
}
