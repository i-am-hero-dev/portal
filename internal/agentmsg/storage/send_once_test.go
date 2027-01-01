//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// However often a message with one id is sent, as after a lost answer, it is stored once;
// one with another id, as of a second hand-out to the same session, is another message.
func TestSendToSessionOnce_StoredOnce(t *testing.T) {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(), Clock: utc.Now,
		Sessions: knownSessions{"a": owner, "b": owner},
	})
	require.NoError(t, err)
	ctx := actor.Set(tenant.Set(context.Background(), owner), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "agent"})
	require.NoError(t, store.Insert(ctx, &agentmsg.Message{ID: bson.NewObjectID(), TenantID: owner, SessionID: "b", Kind: agentmsg.KindDirect, Text: "other", CreatedAt: utc.Now()}))
	id := bson.NewObjectID()
	m := &agentmsg.Message{ID: id, TenantID: owner, SessionID: "a", Kind: agentmsg.KindDirect, Text: "yours", By: "iamhero", CreatedAt: utc.Now(), ExpireAt: utc.Now().Add(agentmsg.DirectTTL)}
	require.NoError(t, store.Insert(ctx, m))
	again := *m
	require.NoError(t, store.Insert(ctx, &again), "the same message a second time")
	for range 2 {
		got, err := svc.SendToSessionOnce(ctx, id, "a", "yours", "iamhero")
		require.NoError(t, err)
		assert.Equal(t, id, got.ID)
	}
	rows, err := store.RecentForSession(ctx, "a", 5)
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}
