//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The one Codex run of a task is found behind more newer runs than the spend
// read returns.
func TestRunStorage_CodexWorked(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(context.Background()))
	old, reviewed, other := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	now := utc.Now()
	run := func(tenantID string, task bson.ObjectID, pipeline string, at time.Time, judges ...string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), TenantID: tenantID, TaskID: task, Pipeline: pipeline, ReviewTasks: judges, State: model.RunCleaned, CreatedAt: at}
	}
	docs := make([]any, 0, 504)
	docs = append(docs, run("alice", old, model.CodexPipeline, now.Add(-time.Hour)),
		run("alice", reviewed, model.CodexPipeline, now, "DEMO-2"), run("bob", other, model.CodexPipeline, now))
	for range 501 {
		docs = append(docs, run("alice", old, model.SessionPipeline, now))
	}
	_, err := ses.Collection("agent_runs").InsertMany(t.Context(), docs)
	require.NoError(t, err)
	ctx := tenant.Set(t.Context(), "alice")
	costs, err := runs.CostRuns(ctx, []bson.ObjectID{old})
	require.NoError(t, err)
	require.True(t, costs[old].Capped, "the Codex run is beyond that read")

	got, err := runs.CodexWorked(ctx, []bson.ObjectID{old, reviewed, other})
	require.NoError(t, err)
	require.Equal(t, []bson.ObjectID{old}, got)
	got, err = runs.CodexWorked(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, got)
}
