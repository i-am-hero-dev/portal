//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
)

// The orchestrators that list the session, for tasks or for reviews.
func TestAsk_NobodyGivesWork(t *testing.T) {
	r, asks := asksOf(t)
	for _, doc := range []bson.M{
		{"goal": "DEMO-1", "sessions": bson.A{"s1"}},
		{"goal": "SHOP-1", "reviewers": bson.A{"s1"}},
		{"goal": "BLOG-1", "sessions": bson.A{"s2"}},
	} {
		doc["tenantID"], doc["projectID"] = r.tenant, bson.NewObjectID()
		r.insert("orchestrator_settings", doc)
	}
	got, err := asks.Using(r.ctx, "s1")
	require.NoError(t, err)
	var goals []string
	for i := range got {
		goals = append(goals, got[i].Goal)
	}
	assert.ElementsMatch(t, []string{"DEMO-1", "SHOP-1"}, goals)
}

// Only a run that finished, of the project of the request and after it, was told of it.
func TestAsk_AfterTheRunThatWasToldIsLost(t *testing.T) {
	r, asks := asksOf(t)
	a := r.asksPut(asks, nil, r.project, "s1", 1, r.now)
	told := func() bool {
		t.Helper()
		ok, err := asks.Told(r.ctx, a)
		require.NoError(t, err)
		return ok
	}
	why := model.Reason{Kind: model.EventAsks, Who: "s1"}
	assert.False(t, told())
	lost := bson.NewObjectID()
	at := r.now.Add(time.Second)
	require.NoError(t, storage.New(r.ses).AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: lost, Role: model.RoleOrchestrator, At: at, Through: at, Log: model.NewLog([]model.Reason{why})}))
	r.insert("agent_runs", bson.M{"_id": lost, "tenantID": r.tenant, "state": "failed"})
	assert.False(t, told(), "it was lost")
	r.told(why, r.now.Add(-time.Second))
	assert.False(t, told(), "a run from before it")
	r.told(model.Reason{Kind: model.EventAsks, Who: "s2"}, at)
	assert.False(t, told(), "of another session")
	r.told(why, at)
	assert.True(t, told())
}

// A renewed claim is no new task, and one that came back and was claimed is one.
func TestWake_ASessionAsksForWorkAndRenewsAClaim(t *testing.T) {
	r, asks := asksOf(t)
	const me = "key1#1-2-3"
	old := bson.NewObjectID()
	bound := func(from time.Time) {
		r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "taskID": old, "from": from})
	}
	bound(r.now.Add(-time.Hour))
	a := r.asksPut(asks, nil, r.project, "s1", 1, r.now)
	bound(r.now.Add(time.Second))
	got := func() int {
		t.Helper()
		n, err := asks.Got(r.ctx, a, r.now.Add(time.Minute))
		require.NoError(t, err)
		return n
	}
	assert.Zero(t, got())

	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "s1"}, bson.M{"$set": bson.M{"mcpCallers": bson.A{me}}})
	require.NoError(t, err)
	at := r.now.Add(2 * time.Second)
	r.put("DEMO-31", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.ID, k.Claim = old, &taskmodel.Claim{ActorID: me, ClaimedAt: at, ExpiresAt: at.Add(time.Hour)}
	})
	assert.Equal(t, 1, got())
}
