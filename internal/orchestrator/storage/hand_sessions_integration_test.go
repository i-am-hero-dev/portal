//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// A session is free while it rests, its computer can be reached and no task waits for it.
func TestFree_AndFreeBut(t *testing.T) {
	r := newHand(t)
	r.open("resting", nil)
	r.open("working", bson.M{"endedAt": nil})
	r.open("bound", bson.M{"taskID": bson.NewObjectID()})
	r.open("away", bson.M{"channelSeenAt": r.now.Add(-time.Hour)})
	r.open("given", nil)
	r.open("expired", nil)
	k := r.put("DEMO-90", taskmodel.StatusTodo, taskmodel.PriorityMedium, func(t *taskmodel.Task) { t.Assignment = r.given("given", r.now.Add(time.Hour)) })
	r.put("DEMO-91", taskmodel.StatusTodo, taskmodel.PriorityMedium, func(t *taskmodel.Task) { t.Assignment = r.given("expired", r.now.Add(-time.Second)) })
	all := []string{"resting", "working", "bound", "away", "given", "expired"}
	free, err := r.events.Free(r.ctx, all, r.now)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"resting", "expired"}, free)
	free, err = r.events.FreeBut(r.ctx, []string{"given"}, k.ID, r.now)
	require.NoError(t, err)
	assert.Equal(t, []string{"given"}, free, "its own assignment does not make it busy")
}

// keeps reports which look keeps the session, zero for none.
func (r *handRig) keeps(session string) bson.ObjectID {
	r.t.Helper()
	var row struct {
		By bson.ObjectID `bson:"handoutBy"`
	}
	require.NoError(r.t, r.ses.Collection("agent_sessions").FindOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": session}).Decode(&row))
	return row.By
}

// One look keeps a session at a time, until its time is over; a look gives back only what
// it still keeps.
func TestReserveSessionAndEndLook(t *testing.T) {
	r := newHand(t)
	r.open("one", nil)
	r.open("two", nil)
	mine, other := bson.NewObjectID(), bson.NewObjectID()
	reserve := func(session string, look bson.ObjectID, at time.Time) bool {
		took, err := r.events.ReserveSession(r.ctx, session, look, at.Add(time.Minute), at)
		require.NoError(t, err)
		return took
	}
	assert.True(t, reserve("one", mine, r.now))
	assert.True(t, reserve("one", mine, r.now), "the same look takes it again")
	assert.False(t, reserve("one", other, r.now), "kept by another look")
	assert.True(t, reserve("two", other, r.now))
	require.NoError(t, r.events.EndLook(r.ctx, []string{"one", "two"}, mine))
	assert.True(t, r.keeps("one").IsZero())
	assert.Equal(t, other, r.keeps("two"))
	assert.True(t, reserve("two", mine, r.now.Add(2*time.Minute)), "an ended reservation is taken over")
}
