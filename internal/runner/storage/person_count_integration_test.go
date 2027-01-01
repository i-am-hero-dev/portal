//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The plan's cap is per person: runners in another tenant count, another
// member's and revoked ones do not, one from before owners were recorded is
// the person's whose tenant it is.
func TestCountActiveOfPerson_EveryTenant(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("runner_person_count")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	in := func(tenantID, person string) context.Context {
		return actor.WithOwner(tenant.Set(context.Background(), tenantID), person)
	}
	gone := utc.Now()
	for _, r := range []*model.Runner{
		{TenantID: "alice", TokenHash: "1"},
		{TenantID: "alice", OwnerID: "alice", TokenHash: "2"},
		{TenantID: "team", OwnerID: "alice", TokenHash: "3"},
		{TenantID: "team", OwnerID: "alice", TokenHash: "4", RevokedAt: &gone},
		{TenantID: "team", OwnerID: "bob", TokenHash: "5"},
	} {
		require.NoError(t, store.Create(in(r.TenantID, "alice"), r))
	}
	for _, c := range []struct {
		tenantID, person string
		want             int64
	}{{"team", "alice", 3}, {"alice", "alice", 3}, {"alice", "", 3}, {"team", "bob", 1}, {"team", "carol", 0}} {
		n, err := store.CountActiveOfPerson(in(c.tenantID, c.person))
		require.NoError(t, err)
		require.Equal(t, c.want, n, "%s in %s", c.person, c.tenantID)
	}
}
