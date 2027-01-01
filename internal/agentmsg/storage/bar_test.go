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
	"iamhero.dev/pkg/utc"
)

// The id decides between a barrier and the store of its message; what was barred or taken back
// is never stored, leased, pulled or listed.
func TestMongo_Bar(t *testing.T) {
	svc, store, ctx := retryService(t, "test_agentmsg_bar", func(m *storage.Mongo) agentmsg.Storage { return m }, utc.Now)
	now := utc.Now()
	message := func(id bson.ObjectID, session string) *agentmsg.Message {
		return &agentmsg.Message{ID: id, TenantID: "u1", OwnerID: "u1", SessionID: session, Kind: agentmsg.KindDirect, Text: "yours", By: "iamhero",
			CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	}
	nothing := func(ctx context.Context, session string) {
		t.Helper()
		left, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: session, For: session}, "runner", now.Add(time.Minute), now, 10)
		require.NoError(t, err)
		assert.Empty(t, left)
		pulled, err := svc.ForSession(ctx, session, "hook")
		require.NoError(t, err)
		assert.Empty(t, pulled)
		listed, err := store.RecentForSession(ctx, session, 10)
		require.NoError(t, err)
		assert.Empty(t, listed)
		many, err := store.RecentForSessions(ctx, []string{session}, 10)
		require.NoError(t, err)
		assert.Empty(t, many[session])
	}

	t.Run("the barrier is first", func(t *testing.T) {
		id := bson.NewObjectID()
		bar, err := store.Bar(ctx, id, "a", now)
		require.NoError(t, err)
		assert.True(t, bar.Barrier)
		require.Error(t, store.Insert(ctx, message(id, "a")), "the late store fails")
		again, err := store.Bar(ctx, id, "a", now)
		require.NoError(t, err)
		assert.True(t, again.Barrier)
		nothing(ctx, "a")
	})
	t.Run("the message is first", func(t *testing.T) {
		id := bson.NewObjectID()
		require.NoError(t, store.Insert(ctx, message(id, "b")))
		got, err := store.Bar(ctx, id, "b", now)
		require.NoError(t, err)
		assert.False(t, got.Barrier)
		assert.Nil(t, got.RecalledAt, "it is judged, not changed")
		free, err := svc.GiveUp(ctx, id, "b")
		require.NoError(t, err)
		assert.True(t, free, "nobody has it")
		require.Error(t, store.Insert(ctx, message(id, "b")), "a repeat of the send after the recall")
		nothing(ctx, "b")
	})
	t.Run("a runner has it", func(t *testing.T) {
		id := bson.NewObjectID()
		require.NoError(t, store.Insert(ctx, message(id, "c")))
		_, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: "c", For: "c"}, "runner", now.Add(time.Minute), now, 10)
		require.NoError(t, err)
		for range 2 { // the second time it is marked already
			free, err := svc.GiveUp(ctx, id, "c")
			require.NoError(t, err)
			assert.False(t, free)
		}
	})
}

// An id that nobody can store any more is answered as barred and leaves no record; one just
// past its deadline is still barred, and a stored message is read whatever the age of its id.
func TestMongo_BarLeavesNoRecordOfAnExpiredID(t *testing.T) {
	_, store, ctx := retryService(t, "test_agentmsg_bar_expired", func(m *storage.Mongo) agentmsg.Storage { return m }, utc.Now)
	now := utc.Now()
	aged := func(age time.Duration) bson.ObjectID {
		id := bson.NewObjectID()
		old := bson.NewObjectIDFromTimestamp(now.Add(-age))
		copy(id[:4], old[:4])
		return id
	}

	gone := aged(48 * time.Hour)
	bar, err := store.Bar(ctx, gone, "a", now)
	require.NoError(t, err)
	assert.True(t, bar.Barrier)
	_, err = store.FindMessage(ctx, gone)
	require.Error(t, err)

	late := aged(24*time.Hour + time.Minute)
	_, err = store.Bar(ctx, late, "a", now)
	require.NoError(t, err)
	_, err = store.FindMessage(ctx, late)
	require.NoError(t, err)

	stored := aged(48 * time.Hour)
	require.NoError(t, store.Insert(ctx, &agentmsg.Message{ID: stored, TenantID: "u1", OwnerID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: "a reminder", CreatedAt: now, ExpireAt: now.Add(time.Hour)}))
	got, err := store.Bar(ctx, stored, "a", now)
	require.NoError(t, err)
	assert.False(t, got.Barrier)
}
