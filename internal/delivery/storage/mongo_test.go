//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongo_SaveFindPerTenant(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_delivery")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	ctx := tenant.Set(context.Background(), "u1")
	taskID := bson.NewObjectID()
	_, err = store.Find(ctx, taskID)
	assert.ErrorIs(t, err, delivery.ErrNotFound)

	d := &model.Delivery{TaskID: taskID, TaskKey: "HERO-99", UpdatedAt: utc.Now()}
	d.SetBranch(model.Branch{Repo: "tggo/iamhero.dev", Name: "f/HERO-99"})
	require.NoError(t, store.Save(ctx, d))
	d.SetPR(&model.PR{Repo: "tggo/iamhero.dev", Number: 7, State: model.PRMerged})
	require.NoError(t, store.Save(ctx, d), "second save replaces, no duplicate key")

	got, err := store.Find(ctx, taskID)
	require.NoError(t, err)
	assert.Equal(t, model.StageMerged, got.Stage())
	assert.Len(t, got.Branches, 1)

	d.AddCommit(model.Commit{SHA: "1111111111111111111111111111111111111111"})
	require.NoError(t, store.Save(ctx, d))
	found, err := store.WithCommits(ctx, []string{"1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"})
	require.NoError(t, err)
	assert.Len(t, found, 1)
	none, err := store.WithCommits(tenant.Set(context.Background(), "u2"), []string{"1111111111111111111111111111111111111111"})
	require.NoError(t, err)
	assert.Empty(t, none)

	_, err = store.Find(tenant.Set(context.Background(), "u2"), taskID)
	assert.ErrorIs(t, err, delivery.ErrNotFound, "another tenant sees nothing")
}

func TestMongo_ByTasks_OneQueryPerTenant(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_delivery_bytasks")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	ctx := tenant.Set(context.Background(), "u1")
	a, b, none := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for _, id := range []bson.ObjectID{a, b} {
		d := &model.Delivery{TaskID: id, TaskKey: "HERO-1", UpdatedAt: utc.Now()}
		d.SetBranch(model.Branch{Repo: "o/r", Name: "f/HERO-1"})
		require.NoError(t, store.Save(ctx, d))
	}
	other := &model.Delivery{TaskID: bson.NewObjectID(), UpdatedAt: utc.Now()}
	other.SetBranch(model.Branch{Repo: "o/r", Name: "f/HERO-2"})
	require.NoError(t, store.Save(tenant.Set(context.Background(), "u2"), other))

	got, err := store.ByTasks(ctx, []bson.ObjectID{a, b, none, other.TaskID})
	require.NoError(t, err)
	assert.Len(t, got, 2, "the two records of this tenant; a task without one and another tenant's task are absent")

	empty, err := store.ByTasks(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}
