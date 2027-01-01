//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// A leased run has the round of its task from the same write, also the round 0 of a task
// that never moved, and a run leased again has the round of that lease.
func TestLease_StoresTheRound(t *testing.T) {
	ctx, runs, now, machine := context.Background(), storage.NewRunStorage(dockermongo.SharedSession(t, "test_lease_round")), utc.Now(), bson.NewObjectID()
	r := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), State: model.RunQueued, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, runs.Create(ctx, r))
	got, err := runs.Get(ctx, "t", r.ID)
	require.NoError(t, err)
	assert.Nil(t, got.TaskRound, "not leased yet")

	for _, round := range []int{0, 3} {
		leased, lerr := runs.Lease(ctx, "t", r.ID, machine, "mac", round, now)
		require.NoError(t, lerr)
		stored, gerr := runs.Get(ctx, "t", r.ID)
		require.NoError(t, gerr)
		for _, x := range []*model.Run{leased, stored} {
			require.NotNil(t, x.TaskRound)
			assert.Equal(t, round, *x.TaskRound)
		}
		ok, qerr := runs.RequeueIfUnconfirmed(ctx, "t", r.ID, &machine, leased.LeaseEpoch, bson.D{{Key: "state", Value: model.RunQueued}, {Key: "runnerID", Value: nil}})
		require.NoError(t, qerr)
		require.True(t, ok)
	}
}
