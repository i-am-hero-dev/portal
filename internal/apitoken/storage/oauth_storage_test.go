//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Rotate works once per refresh hash and never on a revoked record;
// RevokeStale takes idle hand-held tokens only (HERO-266).
func TestMongoStorage_RotateAndRevokeStale(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_apitokens_oauth")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	now := utc.Now()
	exp := now.Add(time.Hour)

	tok := &model.Token{TenantID: "u1", Name: "o", Hash: "a1", RefreshHash: "r1", OAuthClientID: "c", ExpiresAt: &exp, CreatedAt: now}
	require.NoError(t, store.Create(u1, tok))
	// Two ordinary tokens without refreshHash: the sparse unique index allows it.
	old := &model.Token{TenantID: "u1", Name: "old", Hash: "p1", CreatedAt: now.Add(-40 * 24 * time.Hour)}
	require.NoError(t, store.Create(u1, old))
	run := &model.Token{TenantID: "u1", Name: "run", Hash: "p2", RunID: "r", CreatedAt: now.Add(-40 * 24 * time.Hour)}
	require.NoError(t, store.Create(u1, run))

	rot := &apitoken.Rotation{OldRefreshHash: "r1", ClientID: "c", Hash: "a2", RefreshHash: "r2", Prefix: "ihr_x", AccessExpires: exp, RefreshExpires: exp, Now: now}
	require.ErrorIs(t, store.Rotate(context.Background(), &apitoken.Rotation{OldRefreshHash: "r1", ClientID: "other", Now: now}), apitoken.ErrTokenNotFound)
	require.NoError(t, store.Rotate(context.Background(), rot))
	require.ErrorIs(t, store.Rotate(context.Background(), rot), apitoken.ErrTokenNotFound, "old refresh hash is gone")
	got, err := store.FindActiveByHash(context.Background(), "a2")
	require.NoError(t, err)
	assert.Equal(t, tok.ID, got.ID)

	require.NoError(t, store.Revoke(u1, tok.ID, now))
	rot2 := &apitoken.Rotation{OldRefreshHash: "r2", ClientID: "c", Hash: "a3", RefreshHash: "r3", Now: now}
	require.ErrorIs(t, store.Rotate(context.Background(), rot2), apitoken.ErrTokenNotFound, "revoked stays revoked")

	n, err := store.RevokeStale(u1, now.Add(-30*24*time.Hour), now)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "only the idle hand-held token, not the run token")
	require.NoError(t, store.TouchLastUsed(context.Background(), old.ID, now, "203.0.113.9"))
}
