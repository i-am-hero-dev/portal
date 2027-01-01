//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// A write for an offline run holds only for a live run of the tenant that is
// still offline at the lease the writer read.
func TestRunStorage_SetIfOffline(t *testing.T) {
	runs := storage.NewRunStorage(dockermongo.OwnDatabase(t))
	ctx, now := context.Background(), utc.Now()
	require.NoError(t, runs.EnsureIndexes(ctx))
	create := func(state string) *model.Run {
		t.Helper()
		r := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), State: state, LeaseEpoch: 2, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, runs.Create(ctx, r))
		return r
	}
	write := func(r *model.Run, state string) bool {
		t.Helper()
		ok, err := runs.SetIfOffline(ctx, r, bson.D{{Key: "state", Value: state}})
		require.NoError(t, err)
		return ok
	}
	offline := create(model.RunOffline)
	other, older := *offline, *offline
	other.TenantID, older.LeaseEpoch = "bob", 1
	require.False(t, write(&other, model.RunCancelled), "another tenant")
	require.False(t, write(&older, model.RunCancelled), "a lease from before")
	require.False(t, write(create(model.RunRunning), model.RunCancelled), "not offline")
	require.False(t, write(create(model.RunCancelled), model.RunRunning), "ended")

	require.True(t, write(offline, model.RunCancelled))
	stored, err := runs.Get(ctx, "alice", offline.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunCancelled, stored.State)
	require.False(t, stored.Live, "the state takes Live with it")
	require.False(t, write(offline, model.RunRunning), "it is over")
}
