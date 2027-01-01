//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The plan's cap is per person: keys in another tenant count, another
// member's and revoked ones do not, one from before owners were recorded is
// the person's whose tenant it is.
func TestCountActiveOfPerson_EveryTenant(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("token_person_count")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	in := func(tenantID, person string) context.Context {
		return actor.WithOwner(tenant.Set(context.Background(), tenantID), person)
	}
	gone := utc.Now()
	for _, r := range []*model.Token{
		{TenantID: "alice", Hash: "1"},
		{TenantID: "alice", UserID: "alice", Hash: "2"},
		{TenantID: "team", UserID: "alice", Hash: "3"},
		{TenantID: "team", UserID: "alice", Hash: "4", RevokedAt: &gone},
		{TenantID: "team", UserID: "bob", Hash: "5"},
	} {
		require.NoError(t, store.Create(in(r.TenantID, "alice"), r))
	}
	for _, c := range []struct {
		tenantID, person string
		want             int64
	}{{"team", "alice", 3}, {"alice", "alice", 3}, {"alice", "", 3}, {"team", "bob", 1}, {"team", "carol", 0}} {
		n, cerr := store.CountActiveOfPerson(in(c.tenantID, c.person))
		require.NoError(t, cerr)
		require.Equal(t, c.want, n, "%s in %s", c.person, c.tenantID)
	}

	// Revoked tokens stay on record: the count does not load them.
	for i := range 50 {
		require.NoError(t, store.Create(in("team", "alice"), &model.Token{TenantID: "team", UserID: "alice", Hash: fmt.Sprintf("old-%d", i), RevokedAt: &gone}))
	}
	db := ses.Collection("x").Database()
	require.NoError(t, db.RunCommand(context.Background(), bson.D{{Key: "profile", Value: 2}}).Err())
	_, err = store.CountActiveOfPerson(in("alice", "alice"))
	require.NoError(t, err)
	var seen struct {
		Docs int `bson:"docsExamined"`
	}
	require.NoError(t, db.Collection("system.profile").FindOne(context.Background(),
		bson.D{{Key: "command.aggregate", Value: "api_tokens"}}).Decode(&seen))
	require.LessOrEqual(t, seen.Docs, 3, "only the active ones are read")
}
