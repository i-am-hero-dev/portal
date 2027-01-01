//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A session keeps its tasks while they wait, and can take another one meanwhile.
func TestWake_ASessionWhoseTasksWaitIsFree(t *testing.T) {
	r := newHand(t)
	first, other := r.seatsClaimed("DEMO-21", nil), r.seatsClaimed("DEMO-22", nil)
	r.seatsOpen(&first.ID)
	assert.False(t, r.seatsFree(0), "both are worked on")
	hold := func(k *taskmodel.Task, from string, at time.Time) {
		r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": from, "heldLog": bson.A{taskmodel.HeldChange{At: at, Text: "a measurement"}}})
	}
	r.change(first, bson.M{"status": taskmodel.StatusReview, "statusHistory": bson.A{taskmodel.StatusChange{To: taskmodel.StatusReview, ChangedAt: r.now.Add(30 * time.Second)}}})
	assert.False(t, r.seatsFree(time.Minute), "the other one is still worked on")
	assert.False(t, r.seatsIdle(time.Minute))

	hold(other, taskmodel.StatusInProgress, r.now.Add(time.Minute)) // after the end of the turn
	assert.True(t, r.seatsFree(2*time.Minute))
	problem := func(what string) {
		_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "s1"}, bson.M{"$set": bson.M{"deliveryProblem": what}})
		assert.NoError(t, err)
	}
	problem("no-socket")
	assert.False(t, r.seatsIdle(time.Minute), "nothing reaches it")
	problem("")
	assert.True(t, r.seatsIdle(time.Minute))
	r.told(model.Reason{Kind: model.EventIdle, Who: "s1"}, r.now.Add(2*time.Minute))

	// Somebody talks to it: that it is free is no news.
	r.seatsTurn(4 * time.Minute)
	assert.False(t, r.seatsIdle(4*time.Minute))

	// From review to hold it only goes on waiting.
	hold(first, taskmodel.StatusReview, r.now.Add(5*time.Minute))
	r.seatsTurn(6 * time.Minute)
	assert.False(t, r.seatsIdle(6*time.Minute))
	assert.True(t, r.seatsFree(6*time.Minute))

	r.change(other, bson.M{"claim": taskmodel.Claim{ActorID: seatsCaller, ClaimedAt: r.now.Add(7 * time.Minute), ExpiresAt: r.now.Add(time.Hour)}})
	assert.False(t, r.seatsFree(8*time.Minute), "claimed on hold: there is a way around")
}

// A session without a bound task can hold others: it is free when they wait, not before.
func TestWake_AnUnboundSessionHoldsATask(t *testing.T) {
	r := newHand(t)
	held := r.seatsClaimed("DEMO-21", nil)
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "taskID": bson.NewObjectID(), "from": r.now.Add(-time.Hour), "to": r.now})
	r.seatsOpen(nil)
	assert.False(t, r.seatsIdle(0), "it works on the other task")

	r.change(held, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress, "heldLog": bson.A{taskmodel.HeldChange{At: r.now.Add(time.Minute)}}})
	assert.True(t, r.seatsIdle(time.Minute))

	r.change(held, bson.M{"status": taskmodel.StatusDone})
	assert.True(t, r.seatsFree(2*time.Minute), "the claim outlives the closed task")
}
