//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/assistant"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The day's dollar budget is a person's: one in all their tenants, and another
// member's turns do not use it up.
func TestSharedTenant_SpentTodayIsThePersons(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	store := assistant.NewStore(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	in := func(tenantID, person string) context.Context {
		return actor.WithOwner(tenant.Set(context.Background(), tenantID), person)
	}
	add := func(ctx context.Context, usd float64) {
		t.Helper()
		require.NoError(t, store.Add(ctx, &assistant.Message{TaskID: bson.NewObjectID(), Role: assistant.RoleUser, CostUSD: usd}))
	}
	add(in("team", "bob"), 1)
	add(in("bob", "bob"), 2)
	add(in("team", "alice"), 8)
	// Stored before messages named their person.
	_, err := ses.Collection("assistantMessages").InsertOne(context.Background(), bson.D{{Key: "tenantID", Value: "bob"}, {Key: "costUSD", Value: 4.0}, {Key: "createdAt", Value: utc.Now()}})
	require.NoError(t, err)

	for _, c := range []struct {
		tenantID, person string
		want             float64
	}{{"team", "bob", 7}, {"bob", "bob", 7}, {"team", "alice", 8}, {"team", "carol", 0}} {
		got, err := store.SpentToday(in(c.tenantID, c.person))
		require.NoError(t, err)
		require.InDelta(t, c.want, got, 0.001, "%s in %s", c.person, c.tenantID)
	}
}
