//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const seatsCaller = "key1#1-2-3"

// seatsClaimed is a task in progress that s1 claimed; waits: its holder only waits since then.
func (r *handRig) seatsClaimed(key string, waits *time.Time) *taskmodel.Task {
	return r.put(key, taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		at := r.now.Add(-2 * time.Hour)
		k.CreatedAt, k.Claim = at, &taskmodel.Claim{ActorID: seatsCaller, ClaimedAt: at, ExpiresAt: r.now.Add(9 * time.Hour)}
		if waits != nil {
			k.Claim.Waits = &taskmodel.ClaimWait{For: "CI run 12", At: *waits}
		}
	})
}

// seatsOpen is s1, bound to the task or to none, whose turn ends now.
func (r *handRig) seatsOpen(task *bson.ObjectID) {
	r.open("s1", bson.M{"taskID": task, "endedAt": r.now, "mcpCallers": bson.A{seatsCaller}, "channelSeenAt": r.now.Add(time.Hour), "lastEventAt": r.now.Add(time.Hour)})
	r.insert("agent_events", bson.M{"tenantID": r.tenant, "sessionID": "s1", "hookEvent": "Stop", "receivedAt": r.now})
}

// seatsTurn ends a turn of s1 after a while.
func (r *handRig) seatsTurn(after time.Duration) {
	r.t.Helper()
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "s1"}, bson.M{"$set": bson.M{"endedAt": r.now.Add(after)}})
	require.NoError(r.t, err)
	r.insert("agent_events", bson.M{"tenantID": r.tenant, "sessionID": "s1", "hookEvent": "Stop", "receivedAt": r.now.Add(after)})
}

// seatsIdle says whether the minute around the moment tells that s1 is free.
func (r *handRig) seatsIdle(after time.Duration) bool {
	r.t.Helper()
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Sessions: []string{"s1"}, Since: r.now.Add(after - time.Minute), Until: r.now.Add(after + time.Minute)})
	require.NoError(r.t, err)
	for _, e := range events {
		if e.Kind == model.EventIdle && e.SessionID == "s1" {
			return true
		}
	}
	return false
}

func (r *handRig) seatsFree(after time.Duration) bool {
	r.t.Helper()
	ids, err := r.events.Free(r.ctx, []string{"s1"}, r.now.Add(after))
	require.NoError(r.t, err)
	return len(ids) == 1
}

// seatsElsewhere gives s1 a task of another project for six minutes.
func (r *handRig) seatsElsewhere() {
	r.put("SHOP-1", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.ProjectID = bson.NewObjectID()
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", AssignedAt: r.now, ExpiresAt: r.now.Add(6 * time.Minute)}
	})
}

// seatsFreeOnce: a turn of s1 ended while a task of another project waited for it, and the
// assignment ran out. No run was told that s1 is free, so the end of the next turn tells
// it, and once a run finished with it later ones do not.
func (r *handRig) seatsFreeOnce() {
	r.t.Helper()
	assert.False(r.t, r.seatsIdle(0))
	r.seatsTurn(7 * time.Minute)
	assert.True(r.t, r.seatsIdle(7*time.Minute))
	assert.True(r.t, r.seatsIdle(7*time.Minute), "no run that finished was told")
	r.told(model.Reason{Kind: model.EventIdle, Who: "s1"}, r.now.Add(8*time.Minute))
	r.seatsTurn(10 * time.Minute)
	assert.False(r.t, r.seatsIdle(10*time.Minute), "told once")
}

// A task of another project waits for it already: Free leaves it out, and so do the events.
func TestWake_NotFreeWithATaskOfAnotherProject(t *testing.T) {
	r := newHand(t)
	ci := r.seatsClaimed("DEMO-61", &r.now)
	r.seatsElsewhere()
	r.seatsOpen(&ci.ID)
	assert.False(t, r.seatsFree(0))
	r.seatsFreeOnce()

	// It goes on, and waits again: that is news again.
	r.change(ci, bson.M{"claim.waits": nil})
	r.seatsTurn(12 * time.Minute)
	assert.False(t, r.seatsIdle(12*time.Minute))
	r.change(ci, bson.M{"claim.waits": taskmodel.ClaimWait{For: "CI run 13", At: r.now.Add(13 * time.Minute)}})
	r.seatsTurn(15 * time.Minute)
	assert.True(t, r.seatsIdle(15*time.Minute))
}

// The same for one that gave its task back.
func TestWake_AnUnboundSessionWithATaskOfAnotherProject(t *testing.T) {
	r := newHand(t)
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "taskID": bson.NewObjectID(), "from": r.now.Add(-time.Hour), "to": r.now})
	r.seatsElsewhere()
	r.seatsOpen(nil)
	r.seatsFreeOnce()
}

// Two projects list the session, and a run of the other one was told already. Each
// orchestrator has its own work for it, so this one is told too.
func TestWake_FreeForEachProject(t *testing.T) {
	r := newHand(t)
	ci := r.seatsClaimed("DEMO-61", &r.now)
	r.seatsOpen(&ci.ID)
	mine := r.project
	r.project = bson.NewObjectID()
	r.told(model.Reason{Kind: model.EventIdle, Who: "s1"}, r.now.Add(time.Minute))
	r.project = mine
	assert.True(t, r.seatsIdle(0))
}

// The log of an earlier version does not say which session was free: it is told once more.
func TestWake_FreeAfterALogWithoutTheSession(t *testing.T) {
	r := newHand(t)
	ci := r.seatsClaimed("DEMO-61", &r.now)
	r.seatsOpen(&ci.ID)
	r.told(model.Reason{Kind: model.EventIdle}, r.now.Add(time.Minute))
	r.seatsTurn(2 * time.Minute)
	assert.True(t, r.seatsIdle(2*time.Minute))
	r.told(model.Reason{Kind: model.EventIdle, Who: "s1"}, r.now.Add(3*time.Minute))
	r.seatsTurn(5 * time.Minute)
	assert.False(t, r.seatsIdle(5*time.Minute))
}
