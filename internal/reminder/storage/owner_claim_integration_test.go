//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The right to tell the owner goes to one delivery until it is given back.
func TestMongoStorage_ClaimOwnerOnceUntilReleased(t *testing.T) {
	store, tid := storage.NewMongoStorage(dockermongo.PackageDatabase(t)), "claim-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(t.Context(), tid)
	r := &model.Reminder{TenantID: tid, TaskID: bson.NewObjectID(), Channel: model.ChannelWake, CreatedAt: utc.Now()}
	require.NoError(t, store.Create(ctx, r))
	claim := func() bool {
		got, err := store.ClaimOwner(ctx, r.ID)
		require.NoError(t, err)
		return got
	}

	assert.True(t, claim())
	assert.False(t, claim(), "taken")
	require.NoError(t, store.ReleaseOwner(ctx, r.ID))
	assert.True(t, claim(), "given back")
}
