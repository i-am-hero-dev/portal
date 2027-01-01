//go:build integration

package storage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const freedWaiter = "key1#1-2-3" // the process of session s1

// holds stores a task in progress that s1 claimed two hours ago, and maybe waits for CI.
func (r *freedRig) holds(key string, waitsSince *time.Time) *taskmodel.Task {
	return r.put(key, taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		at := r.at().Add(-2 * time.Hour)
		k.CreatedAt, k.Claim = at, &taskmodel.Claim{ActorID: freedWaiter, ClaimedAt: at, ExpiresAt: r.at().Add(9 * time.Hour)}
		if waitsSince != nil {
			k.Claim.Waits = &taskmodel.ClaimWait{For: "CI run 12", At: *waitsSince}
		}
	})
}

// idle1 is s1 between two turns, bound to the task or to none.
func (r *freedRig) idle1(task *bson.ObjectID) {
	r.set1(bson.M{"taskID": task, "endedAt": r.at(), "mcpCallers": bson.A{freedWaiter}, "channelSeenAt": r.at().Add(time.Hour), "lastEventAt": r.at().Add(time.Hour)})
}

func (r *freedRig) set1(set bson.M) {
	r.t.Helper()
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"sessionID": "s1", "tenantID": r.tenant}, bson.M{"$set": set}, options.UpdateOne().SetUpsert(true))
	require.NoError(r.t, err)
}

func (r *freedRig) free1() bool {
	r.t.Helper()
	ids, err := r.handRig.events.Free(r.ctx, []string{"s1"}, r.at())
	require.NoError(r.t, err)
	return len(ids) == 1
}

func toldFreeSession(events []model.Event) bool {
	return slices.ContainsFunc(events, func(e model.Event) bool { return e.Kind == model.EventIdle && e.SessionID == "s1" })
}

// Tasks in progress whose holder only waits take no room; one that it works on does.
func TestWake_ClaimsThatWaitTakeNoSeat(t *testing.T) {
	r := newFreed(t, "s1")
	now := r.at()
	ci := r.holds("DEMO-61", &now)
	other := r.holds("DEMO-62", nil)
	r.idle1(&ci.ID)
	r.skip += freedLater
	assert.False(t, toldFreeSession(r.look()))
	assert.False(t, r.free1(), "it works on the other one")

	r.change(other, bson.M{"claim.waits": taskmodel.ClaimWait{For: "a day of logs", At: r.at()}})
	assert.True(t, r.free1())
	r.skip += freedLater
	assert.True(t, toldFreeSession(r.look()))
	r.skip += freedLater
	assert.False(t, toldFreeSession(r.look()), "told once")

	r.change(ci, bson.M{"claim.expiresAt": r.at().Add(-time.Minute)})
	assert.True(t, r.free1(), "the claim ran out, and nobody went on")
	r.change(ci, bson.M{"claim.actorID": "key2#4-5-6"})
	assert.False(t, r.free1(), "another session waited, this one may work on it")
	r.change(ci, bson.M{"claim.actorID": freedWaiter})

	r.change(ci, bson.M{"claim.waits": nil})
	assert.False(t, r.free1(), "it goes on")
}

// The turn in which everything began to wait can go on for hours: its end is the news.
func TestWake_FreeAtTheEndOfALongTurn(t *testing.T) {
	r := newFreed(t, "s1")
	now := r.at()
	ci := r.holds("DEMO-61", &now)
	r.set1(bson.M{"taskID": ci.ID})
	r.skip += 2 * time.Hour
	r.insert("agent_events", bson.M{"tenantID": r.tenant, "sessionID": "s1", "hookEvent": "Stop", "receivedAt": r.at()})
	r.idle1(&ci.ID)
	r.skip += freedLater
	assert.True(t, toldFreeSession(r.look()))
}

// An unbound session that works on another claim is busy for a task that waits for it.
func TestMoves_FromAnUnboundBusySession(t *testing.T) {
	r := newFreed(t)
	r.holds("DEMO-61", nil)
	r.put("DEMO-63", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", AssignedAt: r.at(), ExpiresAt: r.at().Add(time.Hour)}
	})
	r.open("s2", nil)
	r.idle1(nil)
	mv, err := r.handRig.events.Moves(r.ctx, r.project, []string{"s1", "s2"}, r.at().Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, mv.Tasks, 1)
	assert.Equal(t, "DEMO-63", mv.Tasks[0].TaskKey)

	_, err = r.ses.Collection("tasks").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "key": "DEMO-61"}, bson.M{"$set": bson.M{"claim.waits": taskmodel.ClaimWait{For: "CI", At: r.at()}}})
	require.NoError(t, err)
	mv, err = r.handRig.events.Moves(r.ctx, r.project, []string{"s1", "s2"}, r.at().Add(time.Minute))
	require.NoError(t, err)
	assert.Empty(t, mv.Tasks, "it has room for it")
}
