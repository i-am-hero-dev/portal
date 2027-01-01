//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The history of a session is read newest first through one index that also
// breaks ties by _id, so no sort runs in memory; the older index without
// _id is gone after the indexes are ensured.
func TestIndexPlans_RecentForSession(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	const dbName = "test_agentmsg_plans"
	ses := container.Session(dbName)
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	ctx := tenant.Set(context.Background(), "u1")
	// An older deployment had the index without _id.
	_, err = ses.Collection("agent_messages").Indexes().CreateOne(ctx, oldSessionIndex())
	require.NoError(t, err)
	require.NoError(t, store.EnsureIndexes(ctx))
	require.NoError(t, store.EnsureIndexes(ctx), "a second start finds the old index gone")

	now := utc.Now()
	for i := range 5 {
		require.NoError(t, store.Insert(ctx, &agentmsg.Message{
			TenantID: "u1", SessionID: "s1", Kind: agentmsg.KindDirect, CreatedAt: now.Add(time.Duration(i) * time.Second),
		}))
	}
	ops := mgtest.Profile(t, ses.Collection("x").Database(), "agent_messages", func() {
		got, err := store.RecentForSession(ctx, "s1", 3)
		require.NoError(t, err)
		require.Len(t, got, 3)
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, sessionID: 1, createdAt: -1, _id: -1")
}

func oldSessionIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "sessionID", Value: 1}, {Key: "createdAt", Value: -1}},
		Options: options.Index().SetSparse(true),
	}
}
