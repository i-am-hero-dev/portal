//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestRunStorage_RequeueIfUnconfirmed(t *testing.T) {
	ctx, now, runner := t.Context(), utc.Now(), bson.NewObjectID()
	runs := storage.NewRunStorage(dockermongo.SharedSession(t, "test_requeue"))
	require.NoError(t, runs.EnsureIndexes(ctx))
	queued := func(key string) *model.Run {
		t.Helper()
		r := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), TaskKey: key, Mode: model.ModeAuto,
			State: model.RunQueued, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, runs.Create(ctx, r))
		return r
	}
	requeue := bson.D{{Key: "state", Value: model.RunQueued}, {Key: "runnerID", Value: nil}}

	r := queued("DEMO-1")
	leased, err := runs.Lease(ctx, "t", r.ID, runner, "mac", 0, now)
	require.NoError(t, err)
	ok, err := runs.RequeueIfUnconfirmed(ctx, "other", r.ID, leased.RunnerID, leased.LeaseEpoch, requeue)
	require.NoError(t, err)
	require.False(t, ok, "another tenant cannot requeue it")
	ok, err = runs.RequeueIfUnconfirmed(ctx, "t", r.ID, leased.RunnerID, leased.LeaseEpoch, requeue)
	require.NoError(t, err)
	require.True(t, ok)
	got, err := runs.Get(ctx, "t", r.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunQueued, got.State)
	require.Nil(t, got.RunnerID)
	_, err = runs.UpdateByRunner(ctx, "t", r.ID, runner, bson.D{{Key: "state", Value: model.RunRunning}})
	require.Error(t, err, "a late report of the old runner no longer matches")

	r2 := queued("DEMO-2")
	leased, err = runs.Lease(ctx, "t", r2.ID, runner, "mac", 0, now)
	require.NoError(t, err)
	_, err = runs.UpdateByRunner(ctx, "t", r2.ID, runner, bson.D{{Key: "confirmed", Value: true}})
	require.NoError(t, err)
	ok, err = runs.RequeueIfUnconfirmed(ctx, "t", r2.ID, leased.RunnerID, leased.LeaseEpoch, requeue)
	require.NoError(t, err)
	require.False(t, ok, "a lease confirmed meanwhile is not requeued")
	got, err = runs.Get(ctx, "t", r2.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunPreparing, got.State)
}
