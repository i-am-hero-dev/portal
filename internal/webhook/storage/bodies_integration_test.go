//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/webhook"
)

func TestBodies_OnePerDeliveryUntilDropped(t *testing.T) {
	store, ses := newStore(t)
	ctx := t.Context()
	a := webhook.DeliveryInput{TenantID: "u1", SubscriptionID: "a", EventType: "task.updated", DeliveryID: "e1"}
	b := webhook.DeliveryInput{TenantID: "u1", SubscriptionID: "b", EventType: "task.updated", DeliveryID: "e1"}
	stored := func() int64 {
		n, err := ses.Collection("webhook_bodies").CountDocuments(ctx, bson.D{})
		require.NoError(t, err)
		return n
	}
	require.NoError(t, store.SaveBody(ctx, a, []byte(`{"id":"e1"}`)))
	require.NoError(t, store.SaveBody(ctx, a, []byte(`{"id":"again"}`)), "a redelivered event changes nothing")
	require.NoError(t, store.SaveBody(ctx, b, []byte(`{"id":"e1"}`)))
	assert.EqualValues(t, 2, stored())
	body, err := store.Body(ctx, a)
	require.NoError(t, err)
	assert.Equal(t, `{"id":"e1"}`, string(body))
	n, err := ses.Collection("webhook_bodies").CountDocuments(ctx, bson.D{{Key: "_id", Value: "webhook-delivery-u1-a-e1"}})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "named by the delivery's workflow id")

	other := a
	other.TenantID = "u2"
	_, err = store.Body(ctx, other)
	require.Error(t, err, "another tenant reads nothing")

	require.NoError(t, store.DropBody(ctx, a))
	require.NoError(t, store.DropBody(ctx, b))
	assert.Zero(t, stored(), "a finished delivery leaves no text behind")
	_, err = store.Body(ctx, a)
	require.EqualError(t, err, "the delivery body is no longer stored")
}
