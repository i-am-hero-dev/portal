//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A direct message older than agentmsg.DirectTTL is neither leased by a
// runner nor handed to the session's hook: it has expired.
func TestInbox_ExpiredDirectMessageIsNotHandedOut(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentmsg_expire")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	ctx := tenant.Set(context.Background(), "u1")

	now := utc.Now()
	put := func(text string, minutes int) {
		_, insErr := ses.Collection("agent_messages").InsertOne(ctx, agentmsg.Message{
			ID: bson.NewObjectID(), TenantID: "u1", SessionID: "s1", Kind: agentmsg.KindDirect, Text: text,
			CreatedAt: now.Add(-time.Duration(minutes) * time.Minute),
		})
		require.NoError(t, insErr)
	}
	put("old", 61)
	put("fresh", 59)

	pending, err := store.PendingForSession(ctx, "s1", 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, "fresh", pending[0].Text)

	leased, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: "s1", For: "s1"}, "r1", now.Add(agentmsg.DirectTTL), now, 10)
	require.NoError(t, err)
	require.Len(t, leased, 1)
	assert.Equal(t, "fresh", leased[0].Text)
}
