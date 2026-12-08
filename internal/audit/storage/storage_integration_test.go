//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/audit/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Entries carry the writer's tenantID and every read filters by it (HERO-264).
func TestMongoStorage_EntriesAreTenantScoped(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_audit")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses, zap.NewNop())
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")

	store.Insert(u1, &model.Audit{ObjectResource: "task", ObjectAction: model.ActionInsert, UserID: "u1", ObjectID: "a"})
	store.Insert(u2, &model.Audit{ObjectResource: "project", ObjectAction: model.ActionInsert, UserID: "u2", ObjectID: "b"})
	// Insert is fire-and-forget: wait until both are written.
	require.Eventually(t, func() bool {
		_, n1, _ := store.List(u1, &model.Filter{})
		_, n2, _ := store.List(u2, &model.Filter{})
		return n1 == 1 && n2 == 1
	}, 5*time.Second, 50*time.Millisecond)

	list, _, err := store.List(u1, &model.Filter{})
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "u1", list[0].TenantID)

	_, err = store.FindByID(u2, list[0].ID.Hex())
	require.Error(t, err, "another tenant cannot read the entry by id")
	types, err := store.GetResourceTypes(u1)
	require.NoError(t, err)
	require.Equal(t, []string{"task"}, types)

	_, _, err = store.List(context.Background(), &model.Filter{})
	require.Error(t, err, "no tenant is an error, not an unscoped read")
}
