//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongoStorage(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_apitokens")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")

	tok := &model.Token{TenantID: "u1", Name: "a", Hash: "h1", Prefix: "ihr_ab", Scopes: []string{"tasks:read"}, ActorType: "user", CreatedAt: utc.Now()}
	require.NoError(t, store.Create(u1, tok))
	require.Error(t, store.Create(u1, &model.Token{TenantID: "u1", Hash: "h1"}), "hash is unique")

	got, err := store.FindActiveByHash(context.Background(), "h1")
	require.NoError(t, err)
	require.Equal(t, tok.ID, got.ID)

	list, err := store.FindByTenant(u2)
	require.NoError(t, err)
	require.Empty(t, list, "other tenant sees nothing")
	require.ErrorIs(t, store.Revoke(u2, tok.ID, utc.Now()), apitoken.ErrTokenNotFound)

	require.NoError(t, store.Revoke(u1, tok.ID, utc.Now()))
	_, err = store.FindActiveByHash(context.Background(), "h1")
	require.ErrorIs(t, err, apitoken.ErrTokenNotFound)
}

func TestMongoStorage_RunTokenTTLIndexAndRevokeRun(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_apitokens_ttl")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	specs, err := ses.Collection("api_tokens").Indexes().ListSpecifications(context.Background())
	require.NoError(t, err)
	var ttl *int32
	for _, sp := range specs {
		if sp.Name == "run_token_ttl" {
			ttl = sp.ExpireAfterSeconds
		}
	}
	require.NotNil(t, ttl, "the TTL index exists")
	require.Equal(t, int32(0), *ttl, "documents go when expiresAt passes")

	exp := utc.Now().Add(time.Hour)
	u1 := tenant.Set(context.Background(), "u1")
	run := &model.Token{TenantID: "u1", Hash: "hr", RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp, CreatedAt: utc.Now()}
	other := &model.Token{TenantID: "u2", Hash: "ho", RunID: "r1", CreatedAt: utc.Now()}
	require.NoError(t, store.Create(u1, run))
	require.NoError(t, store.Create(u1, other))

	until := utc.Now().Add(24 * time.Hour).Truncate(time.Millisecond)
	require.NoError(t, store.ExtendRun(context.Background(), "u1", "r1", utc.Now(), until))
	require.NoError(t, store.ExtendRun(context.Background(), "u1", "r1", utc.Now(), until.Add(-time.Hour)))
	got, err := store.FindActiveByHash(context.Background(), "hr")
	require.NoError(t, err)
	require.True(t, until.Equal(*got.ExpiresAt), "never closer")
	require.NoError(t, store.ExtendRun(context.Background(), "u1", "r1", until, until.Add(time.Hour)))
	got, err = store.FindActiveByHash(context.Background(), "hr")
	require.NoError(t, err)
	require.True(t, until.Equal(*got.ExpiresAt), "an expired one stays dead")
	got, err = store.FindActiveByHash(context.Background(), "ho")
	require.NoError(t, err)
	require.Nil(t, got.ExpiresAt)

	require.NoError(t, store.RevokeRun(context.Background(), "u1", "r1", utc.Now()))
	_, err = store.FindActiveByHash(context.Background(), "hr")
	require.ErrorIs(t, err, apitoken.ErrTokenNotFound)
	_, err = store.FindActiveByHash(context.Background(), "ho")
	require.NoError(t, err, "another tenant's token with the same run id stays")
}
