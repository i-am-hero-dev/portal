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

// caller is the name of the MCP calls of session s1.
const caller = "key1#1-2-3"

// claimed is a task in progress that actor holds; waited 0 = the claim does not wait.
func (r *handRig) claimed(key, actorID string, waited time.Duration) *taskmodel.Task {
	return r.put(key, taskmodel.StatusInProgress, taskmodel.PriorityCritical, func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: actorID, ActorType: "agent", ClaimedAt: r.now.Add(-time.Hour), ExpiresAt: r.now.Add(9 * time.Hour)}
		if waited > 0 {
			k.Claim.Waits = &taskmodel.ClaimWait{For: "its deploy", At: r.now.Add(-waited)}
		}
	})
}

func (r *handRig) holder(actorID string) *orchestrator.Holder {
	r.t.Helper()
	h, err := r.events.Holder(r.ctx, actorID, r.now)
	require.NoError(r.t, err)
	return h
}

// A session is busy elsewhere only when it works on a task whose claim does not wait.
func TestHolder_WhichSessionsAndWhetherBusy(t *testing.T) {
	r := newHand(t)
	work := r.claimed("DEMO-90", caller, 0)
	r.open("s1", bson.M{"taskID": work.ID, "mcpCallers": bson.A{caller}})
	for id, name := range map[string]string{"s2": "key1#1-3-4", "s3": "key1#1-4-5", "s4": "key1#1-5-6"} {
		r.open(id, bson.M{"mcpCallers": bson.A{name}})
	}
	r.claimed("DEMO-91", "key1#1-3-4", time.Minute) // it holds two tasks, and both wait
	assert.Equal(t, &orchestrator.Holder{Sessions: []string{"s1"}, BusyIn: "s1"}, r.holder(caller))
	assert.Equal(t, &orchestrator.Holder{Sessions: []string{"s2"}}, r.holder("key1#1-3-4"))
	assert.Equal(t, &orchestrator.Holder{Sessions: []string{"s3"}}, r.holder("key1#1-4-5"), "idle")
	assert.Equal(t, &orchestrator.Holder{Sessions: []string{"s4"}}, r.holder("key1#1-5-6"), "another session of the owner is busy")
	assert.Empty(t, r.holder("key1").Sessions, "nobody can tell the session")

	r.claimed("DEMO-92", "key1#1-4-5", 0)
	assert.Equal(t, "s3", r.holder("key1#1-4-5").BusyIn)
}

// The sessions of another workspace with the same name are not the holder.
func TestHolder_OfThisTenantOnly(t *testing.T) {
	r := newHand(t)
	const other = "key2#2-2-2"
	for _, s := range []struct{ tenantID, owner, session string }{{r.tenant, "bob", "of-alice"}, {r.tenant + "-carol", "carol", "of-carol"}} {
		r.insert("agent_sessions", bson.M{"tenantID": s.tenantID, "ownerID": s.owner, "sessionID": s.session, "mcpCallers": bson.A{other}, "lastEventAt": r.now})
	}
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant + "-carol", "sessionID": "of-carol"}, bson.M{"$set": bson.M{"taskID": bson.NewObjectID()}})
	require.NoError(t, err)
	assert.Equal(t, &orchestrator.Holder{Sessions: []string{"of-alice"}}, r.holder(other))
}

// The heartbeat names an urgent claim that only waits for too long and that iamhero
// did not release: its holder is busy, or nobody can tell who it is.
func TestStuck_AParkedClaim(t *testing.T) {
	r := newHand(t)
	work := r.claimed("DEMO-90", caller, 0)
	r.open("s1", bson.M{"taskID": work.ID, "mcpCallers": bson.A{caller}})
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "s3", "mcpCallers": bson.A{"key1#1-4-5"}, "lastEventAt": r.now})
	r.claimed("DEMO-31", caller, 21*time.Minute)
	r.claimed("DEMO-32", caller, 19*time.Minute)
	r.claimed("DEMO-33", "key1", 21*time.Minute)
	r.claimed("DEMO-34", "key1#1-4-5", 21*time.Minute)
	stuck, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: r.now})
	require.NoError(t, err)
	parked := map[string]string{}
	for _, e := range stuck {
		if e.Kind == model.EventParked {
			parked[e.TaskKey] = e.SessionID
		}
	}
	assert.Equal(t, map[string]string{"DEMO-31": "s1", "DEMO-33": ""}, parked)
}
