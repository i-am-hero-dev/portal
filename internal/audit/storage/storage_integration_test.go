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
	ses := container.Session("test_audit")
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
	require.False(t, list[0].CreatedAt.IsZero(), "the store dates an entry")

	// Every field of an entry is read back.
	whole := &model.Audit{ObjectResource: "runner_danger", ObjectAction: model.ActionUpdate, UserID: "alice", ObjectID: "c", From: "off", To: "on"}
	store.Insert(tenant.Set(context.Background(), "u3"), whole)
	var got []*model.AuditEntry
	require.Eventually(t, func() bool {
		got, _, err = store.List(tenant.Set(context.Background(), "u3"), &model.Filter{})
		return err == nil && len(got) == 1
	}, 5*time.Second, 50*time.Millisecond)
	e := got[0]
	require.Equal(t, *whole, model.Audit{From: e.From, To: e.To, ObjectResource: e.ObjectResource, ObjectAction: e.ObjectAction, UserID: e.UserID, ObjectID: e.ObjectID})

	_, err = store.FindByID(u2, list[0].ID.Hex())
	require.Error(t, err, "another tenant cannot read the entry by id")
	types, err := store.GetResourceTypes(u1)
	require.NoError(t, err)
	require.Equal(t, []string{"task"}, types)

	_, _, err = store.List(context.Background(), &model.Filter{})
	require.Error(t, err, "no tenant is an error, not an unscoped read")
}
