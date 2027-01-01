//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func newSub(ctx context.Context, t *testing.T, store *webhook.Storage) *webhook.Subscription {
	t.Helper()
	sub := &webhook.Subscription{
		TenantID: tenant.MustGet(ctx), Name: "agent", URL: "https://hooks.example.com/x",
		Events: []string{"task.completed"}, Enabled: true, CreatedAt: utc.Now(),
	}
	require.NoError(t, store.CreateSubscription(ctx, sub))
	return sub
}

func TestSubscriptions_OfTheirTenantAndEvent(t *testing.T) {
	store, _ := newStore(t)
	mine, other := tenant.Set(t.Context(), "u1"), tenant.Set(t.Context(), "u2")
	sub := newSub(mine, t, store)
	off := &webhook.Subscription{TenantID: "u1", Events: []string{"task.completed"}}
	require.NoError(t, store.CreateSubscription(mine, off))

	for name, c := range map[string]struct {
		tenantID, event string
		want            int
	}{
		"subscribed, enabled": {"u1", "task.completed", 1},
		"not subscribed":      {"u1", "task.created", 0},
		"other tenant":        {"u2", "task.completed", 0},
	} {
		got, err := store.EnabledFor(t.Context(), c.tenantID, c.event)
		require.NoError(t, err)
		assert.Len(t, got, c.want, name)
	}
	list, err := store.ListSubscriptions(other)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = store.FindSubscription(other, sub.ID)
	require.ErrorIs(t, err, webhook.ErrNotFound)
	require.ErrorIs(t, store.DeleteSubscription(other, sub.ID), webhook.ErrNotFound)
	require.NoError(t, store.DeleteSubscription(mine, sub.ID))
	_, err = store.FindSubscription(mine, sub.ID)
	require.ErrorIs(t, err, webhook.ErrNotFound)
}

func TestSubscriptions_DeliveryOutcomeAndRunningTest(t *testing.T) {
	store, _ := newStore(t)
	ctx := tenant.Set(t.Context(), "u1")
	sub := newSub(ctx, t, store)
	read := func() *webhook.Subscription {
		got, err := store.FindSubscription(ctx, sub.ID)
		require.NoError(t, err)
		return got
	}

	require.NoError(t, store.SaveDeliveryOutcome(ctx, sub.ID, "e1", "failed: answered 502", true))
	require.NoError(t, store.SaveDeliveryOutcome(ctx, sub.ID, "e1", "failed: answered 502", true))
	assert.Equal(t, 1, read().FailCount, "one delivery counts once")
	require.NoError(t, store.SaveDeliveryOutcome(ctx, sub.ID, "e2", "delivered task.completed", false))
	list, err := store.ListSubscriptions(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "delivered task.completed", list[0].LastStatus)
	assert.Equal(t, 0, list[0].FailCount)
	assert.NotNil(t, list[0].LastDeliveryAt)

	require.NoError(t, store.StartTest(ctx, sub.ID, "newer"))
	require.NoError(t, store.EndTest(ctx, sub.ID, "older"))
	assert.Equal(t, "newer", read().TestKey, "a newer test stays")
	require.NoError(t, store.EndTest(ctx, sub.ID, "newer"))
	assert.Empty(t, read().TestKey)
}
