//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
)

// The undeployed list reads the project's records newest first through one
// index, with no in-memory sort.
func TestIndexPlans_Undeployed(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	const dbName = "test_delivery_plans"
	ses := container.Session(dbName)
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	proj := bson.NewObjectID()
	for _, key := range []string{"A-1", "A-2", "A-3"} {
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: proj}
		d.AddCommit(&model.Commit{SHA: key, OnDefault: true})
		require.NoError(t, store.Save(ctx, d))
	}
	ops := mgtest.Profile(t, ses.Collection("x").Database(), "task_deliveries", func() {
		got, err := store.Undeployed(ctx, proj, "production")
		require.NoError(t, err)
		require.Len(t, got, 3)
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, projectID: 1, updatedAt: -1")
}
