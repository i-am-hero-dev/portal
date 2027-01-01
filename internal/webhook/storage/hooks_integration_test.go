//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestHooks_FoundByTokenAndTouched(t *testing.T) {
	store, _ := newStore(t)
	mine, other := tenant.Set(t.Context(), "u1"), tenant.Set(t.Context(), "u2")
	hook := &webhook.InboundHook{TenantID: "u1", Name: "forms", TokenHash: "hash-1", CreatedAt: utc.Now()}
	require.NoError(t, store.CreateHook(mine, hook))

	found, err := store.HookByTokenHash(t.Context(), "hash-1")
	require.NoError(t, err)
	assert.Equal(t, hook.ID, found.ID)
	_, err = store.HookByTokenHash(t.Context(), "hash-2")
	require.ErrorIs(t, err, webhook.ErrNotFound)

	require.NoError(t, store.TouchHook(t.Context(), hook.ID, utc.Now()))
	hooks, err := store.ListHooks(mine)
	require.NoError(t, err)
	require.Len(t, hooks, 1)
	require.NotNil(t, hooks[0].LastUsedAt)

	hooks, err = store.ListHooks(other)
	require.NoError(t, err)
	assert.Empty(t, hooks)
	require.ErrorIs(t, store.DeleteHook(other, hook.ID), webhook.ErrNotFound)
	require.NoError(t, store.DeleteHook(mine, hook.ID))
}

// The cap is of the owner: both kinds in all their tenants, nobody else's.
func TestCount_AllTenantsOfTheOwner(t *testing.T) {
	store, _ := newStore(t)
	ctx := t.Context()
	team, family, other := bson.NewObjectID().Hex(), bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	for _, id := range []string{team, family, other} {
		require.NoError(t, store.CreateSubscription(ctx, &webhook.Subscription{TenantID: id, URL: "https://example.org/hook"}))
		require.NoError(t, store.CreateHook(ctx, &webhook.InboundHook{TenantID: id, TokenHash: "hash-" + id}))
	}
	n, err := store.CountIn(ctx, []string{team, family})
	require.NoError(t, err)
	assert.EqualValues(t, 4, n)
}
