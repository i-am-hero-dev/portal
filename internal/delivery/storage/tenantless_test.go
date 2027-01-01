//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Find, ByTasks and Save are called by the waiter's activities, which have no HTTP
// session: without a tenant they return an error, never panic and never read
// or write across tenants.
func TestMongo_NoTenantIsRefused(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_delivery_notenant")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	taskID := bson.NewObjectID()
	require.NoError(t, store.Save(tenant.Set(context.Background(), "u1"), &model.Delivery{TaskID: taskID, TaskKey: "HERO-1", UpdatedAt: utc.Now()}))

	bare := context.Background()
	assert.NotPanics(t, func() {
		got, ferr := store.Find(bare, taskID)
		require.Error(t, ferr)
		assert.Nil(t, got, "a tenant-less read must not return another tenant's record")
		assert.Equal(t, 401, errx.HTTPStatus(ferr))
		list, berr := store.ByTasks(bare, []bson.ObjectID{taskID})
		require.Error(t, berr)
		assert.Nil(t, list)
		assert.Equal(t, 401, errx.HTTPStatus(berr))
		serr := store.Save(bare, &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "HERO-2", UpdatedAt: utc.Now()})
		require.Error(t, serr)
		assert.Equal(t, 401, errx.HTTPStatus(serr))
		ofPR, perr := store.WithPR(bare, bson.NewObjectID(), 7)
		require.Error(t, perr)
		assert.Nil(t, ofPR)
		assert.Equal(t, 401, errx.HTTPStatus(perr))
	})
}
