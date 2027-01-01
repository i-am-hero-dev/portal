//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/usersession"
	"iamhero.dev/internal/usersession/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongoStorage(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	ses := dockermongo.PackageDatabase(t)

	store := storage.NewMongoStorage(ses)
	ctx := context.Background()
	require.NoError(t, store.EnsureIndexes(ctx))
	require.NoError(t, store.EnsureIndexes(ctx), "idempotent")
	alone, other := newOwner("u1"), newOwner("u2")
	u1, u2 := tenant.Set(ctx, alone), tenant.Set(ctx, other)
	a, b, c, old := alone+"-a", alone+"-b", other+"-c", alone+"-old" // ids are unique across tenants
	now := utc.Now()

	mk := func(id, tid string, age time.Duration, exp time.Duration) *usersession.Session {
		return &usersession.Session{
			ID: id, TenantID: tid, UserID: tid, Label: "Chrome on macOS", Method: "device", Areas: []string{"Work"},
			CreatedAt: now.Add(-age), LastSeenAt: now.Add(-age), ExpiresAt: now.Add(exp),
		}
	}
	require.NoError(t, store.Create(ctx, mk(a, alone, 2*time.Hour, time.Hour)))
	require.NoError(t, store.Create(ctx, mk(b, alone, time.Hour, time.Hour)))
	require.NoError(t, store.Create(ctx, mk(old, alone, 3*time.Hour, -time.Minute)))
	require.NoError(t, store.Create(ctx, mk(c, other, time.Hour, time.Hour)))
	require.Error(t, store.Create(ctx, mk(a, alone, 0, time.Hour)), "ids are unique")

	got, err := store.FindByID(ctx, a)
	require.NoError(t, err)
	require.Equal(t, []string{"Work"}, got.Areas)
	_, err = store.FindByID(ctx, "nope")
	require.ErrorIs(t, err, usersession.ErrNotFound)

	list, err := store.ListByTenant(u1, now)
	require.NoError(t, err)
	require.Len(t, list, 2, "own, unexpired only")
	require.Equal(t, b, list[0].ID, "newest first")

	require.ErrorIs(t, store.Delete(u2, a), usersession.ErrNotFound, "another tenant cannot delete it")
	require.NoError(t, store.Touch(ctx, a, now))
	require.NoError(t, store.Delete(u1, a))
	_, err = store.FindByID(ctx, a)
	require.ErrorIs(t, err, usersession.ErrNotFound)

	// The TTL index exists on expiresAt with expireAfterSeconds 0.
	cur, err := ses.Collection("user_sessions").Indexes().List(ctx)
	require.NoError(t, err)
	var idx []bson.M
	require.NoError(t, cur.All(ctx, &idx))
	found := false
	for _, i := range idx {
		if _, ok := i["expireAfterSeconds"]; ok && strings.Contains(fmt.Sprint(i["key"]), "expiresAt") {
			found = true
		}
	}
	require.True(t, found, "TTL index on expiresAt")
}

// Inside a shared tenant a member lists and signs out only their own browser
// sessions: the records belong to the person (their personal tenant), not to
// the tenant they happen to be working in.
func TestMongoStorage_SharedTenantKeepsSessionsPersonal(t *testing.T) {
	ses := dockermongo.PackageDatabase(t)
	store := storage.NewMongoStorage(ses)
	now := utc.Now()
	base := context.Background()
	alice, bob, shared := newOwner("alice"), newOwner("bob"), newOwner("shared1")
	for _, u := range []string{alice, bob} {
		require.NoError(t, store.Create(base, &usersession.Session{ID: "s-" + u, TenantID: u, UserID: u, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}))
	}
	asAlice := actor.WithPerson(tenant.Set(base, shared), alice)

	list, err := store.ListByTenant(asAlice, now)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "s-"+alice, list[0].ID)

	require.ErrorIs(t, store.Delete(asAlice, "s-"+bob), usersession.ErrNotFound, "alice cannot sign bob out")
	require.NoError(t, store.Delete(asAlice, "s-"+alice))
}
