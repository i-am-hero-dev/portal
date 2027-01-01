//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/thought"
	"iamhero.dev/internal/thought/model"
	"iamhero.dev/internal/thought/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// A note that a job writes has an id of its own: a repeated write makes no second
// one, also after the owner removed the first.
func TestCreate_AnIDIsCapturedOnce(t *testing.T) {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	store := storage.NewMongoStorage(ses, zap.NewNop())
	ctx := tenant.Set(context.Background(), owner)
	id := bson.NewObjectID()
	note := func() error {
		return store.Create(ctx, &model.Thought{ID: id, TenantID: owner, Content: "the budget is used", Status: model.StatusRaw})
	}
	require.NoError(t, note())
	require.ErrorIs(t, note(), thought.ErrThoughtExists)
	require.NoError(t, store.SoftDelete(ctx, id))
	require.ErrorIs(t, note(), thought.ErrThoughtExists)
}
