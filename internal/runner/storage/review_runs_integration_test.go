//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A review runs next to the task's own live run and next to a review of
// another kind, one of each at a time, and is not one of the task's runs.
func TestRunStorage_ReviewRunsHaveTheirOwnLane(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_review_runs")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	runs := storage.NewRunStorage(ses)
	coll := ses.Collection("agent_runs")
	before := mongo.IndexModel{Keys: bson.D{{Key: "taskID", Value: 1}}, Options: options.Index().SetName("one_live_run_per_task").
		SetUnique(true).SetPartialFilterExpression(bson.D{{Key: "live", Value: true}})}
	_, err = coll.Indexes().CreateOne(context.Background(), before)
	require.NoError(t, err)
	require.NoError(t, runs.EnsureIndexes(context.Background()), "over the index of the version before")
	_, err = coll.Indexes().CreateOne(context.Background(), before)
	require.NoError(t, err, "the version before starts again after a rollback")
	require.NoError(t, runs.EnsureIndexes(context.Background()), "again at the next start")
	ctx, task := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	add := func(kind string) error {
		r := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: task, Mode: model.ModeAuto, State: model.RunQueued, CreatedAt: utc.Now(), UpdatedAt: utc.Now()}
		if kind != "" {
			r.Pipeline, r.Lane, r.Review = model.ReviewPipeline, model.ReviewLane(kind, "1a2b3c4d5e6f"), &model.ReviewJob{Kind: kind}
		}
		return runs.Create(ctx, r)
	}
	for _, kind := range []string{"", "check", "security"} {
		require.NoError(t, add(kind), "lane %q", kind)
		require.ErrorIs(t, add(kind), runner.ErrRunLive, "lane %q", kind)
	}
	own, err := runs.ListByTask(ctx, task, 10)
	require.NoError(t, err)
	require.Len(t, own, 1)
	require.Nil(t, own[0].Review)

	// The review of a commit: closing the task it judges does not stop it.
	c := &model.Run{
		ID: bson.NewObjectID(), TenantID: "alice", TaskID: task, Mode: model.ModeAuto, Pipeline: model.CodexPipeline, State: model.RunRunning, KeeperSession: true, SessionHigh: 3, CreatedAt: utc.Now(), UpdatedAt: utc.Now(),
		Lane: model.CommitLane(bson.NewObjectID()), ReviewTasks: []string{"DEMO-1"}, CommitReview: &model.CommitReview{ReviewID: bson.NewObjectID(), SHA: "1a2b3c4d"},
	}
	require.NoError(t, runs.Create(ctx, c), "next to all of them")
	own, err = runs.ListByTask(ctx, task, 10)
	require.NoError(t, err)
	require.Len(t, own, 1)
	stopped, err := runs.StopHostedTask(ctx, "alice", task)
	require.NoError(t, err)
	require.Nil(t, stopped)
	due, err := runs.HostedStopDue(ctx, c)
	require.NoError(t, err)
	require.False(t, due)
	require.NoError(t, runs.Set(ctx, "alice", c.ID, bson.D{{Key: model.NoVerdictField, Value: true}}))
	reviews, err := runs.EndedReviews(ctx, task, "1a2b3c4d", 10)
	require.NoError(t, err)
	require.Empty(t, reviews, "it is not over")
	require.NoError(t, runs.Set(ctx, "alice", c.ID, bson.D{{Key: "state", Value: model.RunFailed}, {Key: "live", Value: false}}))
	reviews, err = runs.EndedReviews(ctx, task, "1a2b3c4d", 10)
	require.NoError(t, err)
	require.Len(t, reviews, 1)
	require.True(t, reviews[0].CommitReview.NoVerdict)
	require.Equal(t, c.CommitReview.ReviewID, reviews[0].CommitReview.ReviewID)
	worked, err := runs.CodexWorked(ctx, []bson.ObjectID{task})
	require.NoError(t, err)
	require.Empty(t, worked, "a review is no work on the task")
}
