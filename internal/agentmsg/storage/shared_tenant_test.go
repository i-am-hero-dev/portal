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
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Two members of one tenant: a message to one's session is not listed, read,
// taken or acked by the other, even with the session's id. A task's message is
// shared with the task.
func TestSharedTenant_SessionMessagesAreOnePersons(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	bg := context.Background()
	ses := container.Session("test_agentmsg_shared")
	require.NoError(t, ses.Connect(bg))
	t.Cleanup(func() { _ = ses.Client().Disconnect(bg) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(bg))

	alice := actor.WithOwner(tenant.Set(bg, "team"), "alice")
	bob := actor.WithOwner(tenant.Set(bg, "team"), "bob")
	now := utc.Now()
	direct := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "team", SessionID: "s1", FromSession: "s2", Kind: agentmsg.KindDirect,
		Text: "secret", By: "alice", CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	require.NoError(t, store.Insert(alice, direct))
	answer := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "team", SessionID: "s1", Kind: agentmsg.KindReply, ReplyTo: direct.ID.Hex(),
		Text: "done", By: "agent", CreatedAt: now, AckAt: &now, ExpireAt: now.Add(time.Hour)}
	require.NoError(t, store.Insert(agentmsg.WithReplyID(alice, "r1"), answer))
	onTask := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "team", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Kind: agentmsg.KindComment,
		Text: "look at this", By: "alice", CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	require.NoError(t, store.Insert(alice, onTask))

	pending, err := store.PendingForSession(bob, "s1", 10)
	require.NoError(t, err)
	assert.Empty(t, pending)
	recent, err := store.RecentForSession(bob, "s1", 10)
	require.NoError(t, err)
	assert.Empty(t, recent)
	batch, err := store.RecentForSessions(bob, []string{"s1"}, 10)
	require.NoError(t, err)
	assert.Empty(t, batch)
	_, err = store.FindMessage(bob, direct.ID)
	assert.Equal(t, 404, errx.HTTPStatus(err))
	answers, err := store.AnswersTo(bob, direct.ID.Hex(), 10)
	require.NoError(t, err)
	assert.Empty(t, answers)
	_, err = store.FindByReplyID(bob, "s1", "r1")
	assert.Equal(t, 404, errx.HTTPStatus(err))

	acked, err := store.TakeDirect(bob, "s1", direct.ID, "hook", now)
	require.NoError(t, err)
	assert.Zero(t, acked)
	seen, err := store.MarkSeen(bob, "s1", []bson.ObjectID{direct.ID}, now)
	require.NoError(t, err)
	assert.Zero(t, seen)

	shared, err := store.FindMessage(bob, onTask.ID)
	require.NoError(t, err)
	assert.Empty(t, shared.OwnerID)
	mine, err := store.PendingForSession(alice, "s1", 10)
	require.NoError(t, err)
	require.Len(t, mine, 1, "nothing bob did took it off the queue")
	assert.Equal(t, "alice", mine[0].OwnerID)
}
