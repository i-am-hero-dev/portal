//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestRecentHosted(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_recent_hosted")
	now := utc.Now()
	run := func(key, owner string, hosted, live bool, ago time.Duration) bson.M {
		return bson.M{"tenantID": "alice", "ownerID": owner, "taskID": bson.NewObjectID(), "taskKey": key, "keeperSession": hosted, "live": live,
			"taskData": "long text", "review": bson.M{"kind": "check", "sha": "abc"}, "updatedAt": now.Add(-ago)}
	}
	_, err := ses.Collection("agent_runs").InsertMany(context.Background(), []any{
		run("DEMO-1", "alice", true, false, 2*time.Hour), run("DEMO-2", "alice", true, true, 72*time.Hour),
		run("DEMO-3", "alice", true, false, time.Minute), run("DEMO-4", "alice", true, false, 72*time.Hour),
		run("DEMO-5", "alice", false, true, 0), run("DEMO-6", "bob", true, true, 0),
	})
	require.NoError(t, err)
	got, err := storage.NewRunStorage(ses).RecentHosted(tenant.Set(context.Background(), "alice"), "", now.Add(-time.Hour), now.Add(-24*time.Hour), 10)
	require.NoError(t, err)
	keys := make([]string, 0, len(got))
	for _, r := range got {
		keys = append(keys, r.TaskKey)
		assert.Empty(t, r.TaskData, "the texts are not read")
		assert.NotNil(t, r.Review)
	}
	assert.Equal(t, []string{"DEMO-3", "DEMO-2", "DEMO-1"}, keys, "a live one however old, nobody else's, hosted ones only")
}

// A run that works for hours without a change of its state stands behind many that
// changed later. The limit is for those that nobody heard of lately, and each
// project has its own.
func TestRecentHosted_TheLimitHidesNoneOfTheLastHour(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_recent_hosted_limit")
	now := utc.Now()
	run := func(key string, live bool, changed, beat time.Duration) bson.M {
		return bson.M{"tenantID": "alice", "ownerID": "alice", "taskID": bson.NewObjectID(), "taskKey": key, "keeperSession": true, "live": live,
			"updatedAt": now.Add(-changed), "lastBeatAt": now.Add(-beat)}
	}
	docs := append(make([]any, 0, 66),
		run("DEMO-1", true, 5*time.Hour, 0),              // works
		run("DEMO-2", false, 5*time.Hour, 5*time.Minute), // heard of lately
		run("DEMO-3", false, 6*time.Hour, 6*time.Hour),
		run("DEMO-4", false, 7*time.Hour, 7*time.Hour),
		run("DEMOS-1", true, 0, 0), // another project whose key begins the same
	)
	lead := run("", true, 8*time.Hour, 0)
	lead["orchestrator"] = bson.M{"projectKey": "DEMO"}
	docs = append(docs, lead)
	for range 60 {
		docs = append(docs, run("SHOP-1", false, 2*time.Hour, 2*time.Hour))
	}
	_, err := ses.Collection("agent_runs").InsertMany(context.Background(), docs)
	require.NoError(t, err)
	store := storage.NewRunStorage(ses)
	keys := func(project string, limit int64) []string {
		t.Helper()
		got, err := store.RecentHosted(tenant.Set(context.Background(), "alice"), project, now.Add(-time.Hour), now.Add(-24*time.Hour), limit)
		require.NoError(t, err)
		out := make([]string, 0, len(got))
		for _, r := range got {
			out = append(out, r.TaskKey)
		}
		return out
	}
	assert.Equal(t, []string{"DEMO-1", "DEMO-2", "", "DEMO-3"}, keys("DEMO", 1))
	all := keys("", 60)
	assert.Len(t, all, 64, "four of the last hour and 60 older ones")
	assert.Subset(t, all, []string{"DEMO-1", "DEMO-2", "DEMOS-1", ""})
}

// Hosted runs are few among all runs, and those are long documents.
func TestRecentHosted_ReadsOnlyHostedRuns(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx, now := tenant.Set(context.Background(), "alice"), utc.Now()
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(ctx))
	docs := make([]any, 300)
	for i := range docs {
		docs[i] = bson.M{"tenantID": "alice", "ownerID": "alice", "taskID": bson.NewObjectID(), "keeperSession": i%30 == 0, "live": false, "updatedAt": now.Add(-time.Duration(i) * time.Minute)}
	}
	_, err := ses.Collection("agent_runs").InsertMany(ctx, docs)
	require.NoError(t, err)
	db := ses.Collection("agent_runs").Database()
	require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err())
	got, err := runs.RecentHosted(ctx, "", now.Add(-time.Hour), now.Add(-24*time.Hour), 60)
	require.NoError(t, err)
	require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err())
	assert.Len(t, got, 10)

	cur, err := db.Collection("system.profile").Find(ctx, bson.M{"op": "query", "ns": db.Name() + ".agent_runs"})
	require.NoError(t, err)
	var reads []struct {
		Docs int `bson:"docsExamined"`
	}
	require.NoError(t, cur.All(ctx, &reads))
	require.Len(t, reads, 2)
	for _, r := range reads {
		assert.LessOrEqual(t, r.Docs, 10)
	}
}

// Whether the price of a run is whole can be told from the fields the list reads.
func TestRecentHosted_KeepsWhatAPriceNeeds(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_recent_hosted_price")
	now := utc.Now()
	_, err := ses.Collection("agent_runs").InsertOne(context.Background(), bson.M{"tenantID": "alice", "ownerID": "alice", "taskKey": "DEMO-1", "keeperSession": true,
		"live": true, "state": "running", "updatedAt": now, "sessionHigh": 3, "hosted": bson.M{"seq": 3, "costUSD": 0.4, "costWhole": false}})
	require.NoError(t, err)
	got, err := storage.NewRunStorage(ses).RecentHosted(tenant.Set(context.Background(), "alice"), "", now.Add(-time.Hour), now.Add(-24*time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, 1, got[0].Cost().Unknown)
}

// The list tells what the session of an orchestrator waits for.
func TestRecentHosted_KeepsWhatAnOrchestratorWaitsFor(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_recent_hosted_waits")
	now := utc.Now()
	ctx := tenant.Set(context.Background(), "alice")
	read := func(tick bson.M) *model.Run {
		id := bson.NewObjectID()
		_, err := ses.Collection("agent_runs").InsertOne(ctx, bson.M{"_id": id, "tenantID": "alice", "ownerID": "alice", "taskID": id, "lane": id.Hex(), "taskKey": "DEMO-1", "keeperSession": true,
			"live": true, "state": "running", "updatedAt": now, "orchestrator": bson.M{"projectKey": "DEMO", "tick": tick}})
		require.NoError(t, err)
		got, err := storage.NewRunStorage(ses).RecentHosted(ctx, "", now.Add(-time.Hour), now.Add(-24*time.Hour), 10)
		require.NoError(t, err)
		for _, r := range got {
			if r.ID == id {
				return r
			}
		}
		t.Fatal("not listed")
		return nil
	}
	_, waits := read(bson.M{"at": now.Add(-time.Hour), "fullAt": now}).WaitsForPlace(now)
	assert.True(t, waits)
	assert.True(t, read(bson.M{"at": now.Add(-time.Hour), "takenAt": now, "endedAt": now}).WaitsForTick())
}
