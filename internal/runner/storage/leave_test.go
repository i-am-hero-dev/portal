//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Leaving a tenant revokes the person's machines there and nowhere else.
func TestRevokeAll_OnlyThePersonsMachinesInTheTenant(t *testing.T) {
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := context.Background()
	for _, row := range [][2]string{{"team", "bob"}, {"team", "alice"}, {"bob", "bob"}} {
		require.NoError(t, store.Create(ctx, &model.Runner{TenantID: row[0], OwnerID: row[1], Name: "laptop", TokenHash: row[0] + row[1], CreatedAt: utc.Now()}))
	}
	of := func(tenantID, person string) context.Context {
		return actor.WithOwner(tenant.Set(ctx, tenantID), person)
	}
	n, err := store.RevokeAll(of("team", "bob"), utc.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = store.RevokeAll(of("team", "bob"), utc.Now())
	require.NoError(t, err)
	assert.Zero(t, n, "a repeat finds nothing to do")
	for who, want := range map[[2]string]int{{"team", "bob"}: 0, {"team", "alice"}: 1, {"bob", "bob"}: 1} {
		list, err := store.FindActive(of(who[0], who[1]))
		require.NoError(t, err)
		assert.Len(t, list, want, "%v", who)
	}
}

// Only the person's own part of the project's settings goes.
func TestForgetPerson_KeepsTheRestOfTheRunDefaults(t *testing.T) {
	store := storage.NewDefaultStorage(dockermongo.OwnDatabase(t))
	ctx, project := tenant.Set(context.Background(), "team"), bson.NewObjectID()
	require.NoError(t, store.Put(ctx, &model.RunDefault{TenantID: "team", ProjectID: project, ProjectKey: "DEMO", AutoMerge: true, Members: map[string]model.OwnDefaults{
		"bob": {LendRepos: []string{"acme/app"}, Danger: true}, "carol": {Danger: true},
	}}))
	require.NoError(t, store.ForgetPerson(ctx, "bob"))
	row, err := store.ForProject(ctx, project)
	require.NoError(t, err)
	assert.Equal(t, map[string]model.OwnDefaults{"carol": {Danger: true}}, row.Members)
	assert.True(t, row.AutoMerge, "the project's own settings stay")
	assert.False(t, row.Rev.IsZero(), "a save made from the old row is refused")
}
