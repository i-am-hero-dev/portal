//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestRunStorage_LeaseEpoch(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, container.Stop()) })
	ses := container.Session("test_lease_epoch")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { require.NoError(t, ses.Client().Disconnect(context.Background())) })
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(context.Background()))
	ctx := context.Background()

	now := utc.Now()
	id := bson.NewObjectID()
	r := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), State: model.RunQueued, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, runs.Create(ctx, r))
	grant, err := runs.Lease(proto.WithLeaseEpoch(ctx, 0), "t", r.ID, id, "paired", 0, now)
	require.NoError(t, err)
	require.EqualValues(t, 1, grant.LeaseEpoch)
	beat := bson.D{{Key: "keeperSession", Value: true}, {Key: "sessionID", Value: movedSession}, {Key: "lastBeatAt", Value: now}, {Key: "state", Value: model.RunRunning}}
	session := proto.WithLeaseEpoch(ctx, grant.LeaseEpoch)
	live, err := runs.UpdateByRunner(session, "t", r.ID, id, beat)
	require.NoError(t, err)
	t.Run("readopt", func(t *testing.T) {
		resumed, err := runs.UpdateByRunner(proto.WithLeaseEpoch(ctx, 1), "t", r.ID, id, beat)
		require.NoError(t, err)
		require.Equal(t, live.LeaseEpoch, resumed.LeaseEpoch)
		expired, err := runs.ExpireKeeper(ctx, live, now)
		require.NoError(t, err)
		require.False(t, expired)
	})
	// Simulate the workflow checking the same snapshot twice.
	for _, want := range []bool{true, false} {
		expired, expireErr := runs.ExpireKeeper(ctx, live, now.Add(model.ReadoptionTimeout))
		require.NoError(t, expireErr)
		require.Equal(t, want, expired)
	}
	t.Run("deadline", func(t *testing.T) {
		offline, err := runs.Get(ctx, "t", r.ID)
		require.NoError(t, err)
		require.Equal(t, model.RunOffline, offline.State)
		require.EqualValues(t, 2, offline.LeaseEpoch)
		require.NotNil(t, offline.LostAt, "the time of the loss is kept")
		require.Equal(t, "runner offline", offline.Reason)
		require.Equal(t, model.KeeperExpired, offline.KeeperIssue)
		require.Equal(t, id, *offline.RunnerID)
		_, err = runs.Lease(session, "t", r.ID, bson.NewObjectID(), "other", 0, now)
		require.ErrorIs(t, err, runner.ErrRunNotFound)
	})
	t.Run("stale", func(t *testing.T) {
		_, err := runs.UpdateByRunner(session, "t", r.ID, id, bson.D{{Key: "reason", Value: "late receipt"}})
		require.ErrorIs(t, err, runner.ErrStaleEpoch)
		stored, err := runs.Get(ctx, "t", r.ID)
		require.NoError(t, err)
		require.Equal(t, "runner offline", stored.Reason)
	})

	t.Run("same runner receives a new grant", func(t *testing.T) {
		queued := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), State: model.RunQueued, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, runs.Create(ctx, queued))
		first, err := runs.Lease(session, "t", queued.ID, id, "paired", 0, now)
		require.NoError(t, err)
		reset := bson.D{{Key: "state", Value: model.RunQueued}, {Key: "runnerID", Value: nil}}
		ok, err := runs.RequeueIfUnconfirmed(ctx, "t", first.ID, &id, first.LeaseEpoch, reset)
		require.NoError(t, err)
		require.True(t, ok)
		_, err = runs.Lease(ctx, "t", first.ID, id, "legacy", 0, now)
		require.ErrorIs(t, err, runner.ErrRunNotFound)
		next, err := runs.Lease(session, "t", first.ID, id, "paired", 0, now)
		require.NoError(t, err)
		require.Equal(t, first.LeaseEpoch+1, next.LeaseEpoch)
		ok, err = runs.RequeueIfUnconfirmed(ctx, "t", first.ID, &id, first.LeaseEpoch, reset)
		require.NoError(t, err)
		require.False(t, ok)
		_, err = runs.UpdateByRunner(proto.WithLeaseEpoch(ctx, first.LeaseEpoch), "t", first.ID, id, beat)
		require.ErrorIs(t, err, runner.ErrStaleEpoch)
		_, err = runs.UpdateByRunner(proto.WithLeaseEpoch(ctx, next.LeaseEpoch), "t", first.ID, id, beat)
		require.NoError(t, err)
	})
}
