//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/internal/push/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongoStorage_TenantIsolationAndUniqueEndpoint(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_push")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "indexes are idempotent")
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")

	mk := func(tid, ep string) *model.Subscription {
		return &model.Subscription{TenantID: tid, UserID: tid, Endpoint: ep, P256dh: "k", Auth: "a", UserAgent: "ua", CreatedAt: utc.Now()}
	}
	a := mk("u1", "https://push.example/a")
	require.NoError(t, store.Upsert(u1, a))
	require.False(t, a.ID.IsZero())

	again := mk("u1", "https://push.example/a")
	again.Auth = "a2"
	require.NoError(t, store.Upsert(u1, again))
	require.Equal(t, a.ID, again.ID, "one document per endpoint")
	list, err := store.ListByUser(u1, "u1")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "a2", list[0].Auth)
	require.Equal(t, a.CreatedAt.UnixMilli(), list[0].CreatedAt.UnixMilli(), "createdAt is kept on refresh")

	// Another tenant cannot take the endpoint over (HERO-264): conflict, u1 keeps it.
	taken := mk("u2", "https://push.example/a")
	require.ErrorIs(t, store.Upsert(u2, taken), push.ErrEndpointTaken)
	list, err = store.ListByUser(u1, "u1")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "a2", list[0].Auth, "the device was not changed")

	// An existing endpoint also remains owned when both members share a workspace.
	shared := tenant.Set(context.Background(), "shared")
	alice := mk("shared", "https://push.example/shared")
	alice.UserID = "alice"
	require.NoError(t, store.Upsert(shared, alice))
	bob := *alice
	bob.UserID, bob.Auth = "bob", "new-auth"
	require.ErrorIs(t, store.Upsert(shared, &bob), push.ErrEndpointTaken)
	require.ErrorIs(t, store.DeleteByID(shared, "bob", alice.ID), push.ErrNotFound)
	require.NoError(t, store.DeleteByEndpoint(shared, "bob", alice.Endpoint))
	own, err := store.ListByUser(shared, "alice")
	require.NoError(t, err)
	require.Len(t, own, 1)
	require.Equal(t, alice.Auth, own[0].Auth)
	other, err := store.ListByUser(shared, "bob")
	require.NoError(t, err)
	require.Empty(t, other)

	b := mk("u1", "https://push.example/b")
	require.NoError(t, store.Upsert(u1, b))
	byTenant, err := store.ListByTenant(u1)
	require.NoError(t, err)
	require.Len(t, byTenant, 2, "u1 sees only its own devices (a and b)")
	_, err = store.ListByTenant(context.Background())
	require.Error(t, err, "no tenant is an error, not an unscoped read")

	// Another tenant cannot delete u1's device.
	require.ErrorIs(t, store.DeleteByID(u2, "u2", b.ID), push.ErrNotFound)
	require.NoError(t, store.DeleteByEndpoint(u2, "u2", b.Endpoint))
	byTenant, err = store.ListByTenant(u1)
	require.NoError(t, err)
	require.Len(t, byTenant, 2)

	require.NoError(t, store.Forget(u2, b.ID), "forget is tenant-scoped and does not touch u1's device")
	byTenant, err = store.ListByTenant(u1)
	require.NoError(t, err)
	require.Len(t, byTenant, 2)
	require.NoError(t, store.Forget(u1, b.ID))
	byTenant, err = store.ListByTenant(u1)
	require.NoError(t, err)
	require.Len(t, byTenant, 1)
	require.Error(t, store.Forget(context.Background(), bson.NewObjectID()))

	require.NoError(t, store.DeleteByEndpoint(u1, "u1", a.Endpoint))
	require.NoError(t, store.DeleteByEndpoint(u1, "u1", a.Endpoint), "deleting twice is fine")
	require.NoError(t, store.Upsert(u2, mk("u2", "https://push.example/a")), "free again once the owner removed it")
}
