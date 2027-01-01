//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The cost of the day reads the runs of the day, once each, and not the history
// of the tenant. A change of the filter can lose the indexes without a word.
func TestDay_ReadsOnlyTheRunsOfTheDay(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(context.Background(), tid)
	require.NoError(t, storage.New(ses).EnsureIndexes(ctx))
	require.NoError(t, runnerstore.NewRunStorage(ses).EnsureIndexes(ctx))
	require.NoError(t, runnerstore.NewSessionStore(ses).EnsureIndexes(ctx))
	now := utc.Now()
	const today = 20
	runs := make([]any, 3000)
	for i := range runs {
		at := now
		if i >= today {
			at = now.Add(-time.Duration(i) * 48 * time.Hour)
		}
		runs[i] = bson.M{
			"tenantID": tid, "taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-1"}, "live": false, "createdAt": at, "updatedAt": at,
			"sessionHigh": 1, "hosted": bson.M{"costUSD": 0.1, "costAt": at},
		}
	}
	delete(runs[0].(bson.M), "reviewTasks")
	runs[0].(bson.M)["qa"] = bson.M{"sha": "a1a1a1a"} // a walk of an epic is a review too
	coll := ses.Collection("agent_runs")
	_, err := coll.InsertMany(ctx, runs)
	require.NoError(t, err)
	reads := mgtest.Profile(t, coll.Database(), "agent_runs", func() {
		_, err = storage.NewFacts(ses).Reviews(ctx, bson.NewObjectID(), now.Add(-time.Hour))
		require.NoError(t, err)
	})
	require.Len(t, reads, 1, "one read for all the reviews")
	require.EqualValues(t, today, reads[0].Returned)
	require.LessOrEqual(t, reads[0].DocsExamined, int64(3*today), reads[0].Plan)
}

// An activity has no session of a person: without a tenant the read is refused, it
// neither panics nor reads the reviews of everybody.
func TestReviews_WithoutATenant(t *testing.T) {
	_, err := storage.NewFacts(dockermongo.PackageDatabase(t)).Reviews(context.Background(), bson.NewObjectID(), utc.Now())
	require.ErrorContains(t, err, "no tenant")
}
