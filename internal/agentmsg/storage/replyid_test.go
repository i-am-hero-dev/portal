//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// A reply posted again with the same reply_id (the relay lost the response
// and retried) is stored once and forwarded once; the retry returns the
// first message. Replies without an id still all count, and the id is per
// session.
func TestInbox_ReplyIDMakesTheReplyIdempotent(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentmsg_replyid")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: knownSessions{"a": "u1", "b": "u1", "c": "u1"},
	})
	require.NoError(t, err)
	ctx := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "agent"})

	q, err := svc.SendFromSession(ctx, "b", "a", "ping")
	require.NoError(t, err)
	first, err := svc.ReplyAndForwardOnce(ctx, "b", "pong", q.ID.Hex(), "reply-0001")
	require.NoError(t, err)
	again, err := svc.ReplyAndForwardOnce(ctx, "b", "pong", q.ID.Hex(), "reply-0001")
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID, "the retry returns the stored reply")

	fromB, err := store.RecentForSession(ctx, "b", 20)
	require.NoError(t, err)
	replies := 0
	for _, m := range fromB {
		if m.Kind == agentmsg.KindReply {
			replies++
		}
	}
	assert.Equal(t, 1, replies, "one reply")
	toA, err := store.RecentForSession(ctx, "a", 20)
	require.NoError(t, err)
	assert.Len(t, toA, 1, "one forward to the asking session")

	// Same id from another session is another reply; no id never collides.
	other, err := svc.ReplyAndForwardOnce(ctx, "c", "x", "", "reply-0001")
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, other.ID)
	m1, err := svc.ReplyAndForwardOnce(ctx, "c", "y", "", "")
	require.NoError(t, err)
	m2, err := svc.ReplyAndForwardOnce(ctx, "c", "y", "", "")
	require.NoError(t, err)
	assert.NotEqual(t, m1.ID, m2.ID)

	_, err = svc.ReplyAndForwardOnce(ctx, "c", "z", "", "bad id!")
	require.Error(t, err, "a malformed reply_id is refused")
}

// Two identical posts at the same moment (the unique index decides) end as
// one reply.
func TestInbox_ReplyIDRaceStoresOne(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentmsg_replyid_race")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: knownSessions{"b": "u1"},
	})
	require.NoError(t, err)
	ctx := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "agent"})

	var wg sync.WaitGroup
	ids := make([]string, 6)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, rerr := svc.ReplyAndForwardOnce(ctx, "b", "same", "", "race-0001")
			if assert.NoError(t, rerr) {
				ids[i] = m.ID.Hex()
			}
		}()
	}
	wg.Wait()
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
	recent, err := store.RecentForSession(ctx, "b", 20)
	require.NoError(t, err)
	assert.Len(t, recent, 1)
}
