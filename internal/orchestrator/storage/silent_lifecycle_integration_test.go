//go:build integration

package storage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	taskstorage "iamhero.dev/internal/task/storage"
)

// From a message that waits to the next session: the deadline moves with the delivery, the
// end is stored once, read back, told to the orchestrator and the task is free.
func TestSilent_FromTheDeliveryToTheNextSession(t *testing.T) {
	r := newHand(t)
	tasks := taskstorage.NewMongoStorage(r.ses, zap.NewNop())
	settle := bson.NewObjectID()
	r.hung(time.Hour)
	work := r.sent("DEMO-2", 0, func(k *taskmodel.Task) {
		k.Assignment.ByID, k.Assignment.Note = taskmodel.HandOutActor, taskmodel.WorkNote
	})
	text := r.sent("DEMO-3", 0, func(k *taskmodel.Task) { k.Assignment.Settle = &settle })

	got, next := r.seatsDeclined()
	assert.Empty(t, got, "not delivered yet")
	assert.WithinDuration(t, r.now.Add(orchestrator.SilentAfter), next, 10*time.Millisecond)

	_, err := r.ses.Collection("agent_messages").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant},
		bson.M{"$set": bson.M{"deliveredAt": r.ago(orchestrator.SilentAfter)}})
	require.NoError(t, err)
	got, _ = r.seatsDeclined()
	require.Len(t, got, 2)
	for i := range got {
		for _, first := range []bool{true, false} {
			ok, err := tasks.DeclineAssignment(r.ctx, got[i].TaskID, &got[i].Decline)
			require.NoError(t, err)
			assert.Equal(t, first, ok, "one end")
		}
	}

	read := func(id bson.ObjectID) *taskmodel.Task {
		k, err := tasks.FindByID(r.ctx, id)
		require.NoError(t, err)
		return k
	}
	for _, k := range []*taskmodel.Task{read(work.ID), read(text.ID)} {
		assert.Nil(t, k.Assignment)
		require.NotNil(t, k.LastAssignmentEnd)
		assert.Equal(t, taskmodel.EndSilent, k.LastAssignmentEnd.How)
		require.Len(t, k.Refusals, 1)
		assert.True(t, k.Refusals[0].Silent)
	}
	assert.Len(t, read(work.ID).WorkRefusals, 1, "work of the hand-out counts")
	assert.Empty(t, read(text.ID).WorkRefusals)
	assert.Equal(t, &settle, read(text.ID).LastAssignmentEnd.Settle, "the step is kept")

	woke := slices.DeleteFunc(r.between(r.now.Add(-time.Minute), r.now.Add(time.Minute)),
		func(e string) bool { return e != string(model.EventDeclined)+" DEMO-2" })
	assert.Len(t, woke, 1, "one wake for the refused work")

	ok, err := tasks.SetAssignment(r.ctx, read(work.ID), &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "two",
		AssignedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}, nil, r.now)
	require.NoError(t, err)
	assert.True(t, ok, "another session gets it at once")
}

func TestSilent_AClaimAndTheSilentEndInBothOrders(t *testing.T) {
	for name, claimFirst := range map[string]bool{"the claim first": true, "the end first": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			tasks := taskstorage.NewMongoStorage(r.ses, zap.NewNop())
			r.hung(time.Hour)
			k := r.sent("DEMO-2", time.Hour, nil)
			got, _ := r.seatsDeclined()
			require.Len(t, got, 1)
			claim := func() {
				ok, err := tasks.SetClaim(r.ctx, k.ID, &taskmodel.Claim{ActorID: "key#one", ClaimedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}, r.now)
				require.NoError(t, err)
				assert.True(t, ok)
			}
			if claimFirst {
				claim()
			}
			ended, err := tasks.DeclineAssignment(r.ctx, k.ID, &got[0].Decline)
			require.NoError(t, err)
			assert.Equal(t, !claimFirst, ended)
			if !claimFirst {
				claim()
			}
			stored, err := tasks.FindByID(r.ctx, k.ID)
			require.NoError(t, err)
			assert.NotNil(t, stored.Claim)
			assert.Len(t, stored.Refusals, map[bool]int{true: 0, false: 1}[claimFirst])
		})
	}
}

// Taking the work back ends no turn: the gate stays shut until the session shows activity.
func TestSilent_AWithdrawalLeavesAHungTurnShut(t *testing.T) {
	r := newHand(t)
	tasks := taskstorage.NewMongoStorage(r.ses, zap.NewNop())
	r.hung(orchestrator.StaleTurnAfter)
	k := r.sent("DEMO-2", time.Minute, nil)
	ok, err := tasks.ClearAssignment(r.ctx, k.ID, k.Assignment, taskmodel.EndWithdrawn, r.now)
	require.NoError(t, err)
	require.True(t, ok)

	shut := func() bool {
		got, err := r.events.Silent(r.ctx, []string{"one"}, r.now)
		require.NoError(t, err)
		return got["one"] != nil
	}
	assert.True(t, shut())
	r.seatsSession(bson.M{"lastEventAt": r.now})
	assert.False(t, shut(), "it made a tool call")
}
