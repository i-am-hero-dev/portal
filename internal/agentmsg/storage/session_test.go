//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// knownSessions fakes agent_sessions: the sessions that exist per tenant,
// all with a live channel.
type knownSessions map[string]string // sessionID → tenantID

func (k knownSessions) FindSession(ctx context.Context, sid string) (*eventmodel.Session, error) {
	if k[sid] != tenant.Get(ctx) {
		return nil, agentevent.ErrSessionNotFound
	}
	now := utc.Now()
	return &eventmodel.Session{SessionID: sid, ChannelSeenAt: &now}, nil
}

func (knownSessions) FindMCPSession(context.Context, string) (*eventmodel.Session, error) {
	return nil, agentevent.ErrSessionNotFound
}

// A direct message waits until a channel takes it, is handed over once,
// stays in the history, and cannot be sent to another tenant's session.
func TestInbox_DirectMessageToSession(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentmsg_direct")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: knownSessions{"s1": "u1", "s2": "u2"},
	})
	require.NoError(t, err)

	owner := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "u1", Type: actor.TypeUser})

	m, err := svc.SendToSession(owner, "s1", "  stop and commit  ", "")
	require.NoError(t, err)
	assert.Equal(t, "stop and commit", m.Text)
	assert.Equal(t, "the owner", m.By)
	id := bson.NewObjectID()
	first, err := svc.SendToSessionOnce(owner, id, "s1", "from the dispatcher", "dispatcher")
	require.NoError(t, err)
	retry, err := svc.SendToSessionOnce(owner, id, "s1", "from the dispatcher", "dispatcher")
	require.NoError(t, err)
	require.Equal(t, first.ID, retry.ID)

	_, err = svc.SendToSession(owner, "s2", "x", "")
	assert.Equal(t, 404, errx.HTTPStatus(err), "another tenant's session is not found")
	_, err = svc.SendToSession(owner, "s1", "   ", "")
	assert.Equal(t, 422, errx.HTTPStatus(err), "empty text")

	got, err := svc.ForSession(owner, "s1", "hook")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "stop and commit", got[0].Text, "oldest first")
	assert.Equal(t, agentmsg.KindDirect, got[0].Kind)

	got, err = svc.ForSession(owner, "s1", "hook")
	require.NoError(t, err)
	assert.Empty(t, got, "handed over once")

	hist, err := svc.SessionHistory(owner, "s1", 5)
	require.NoError(t, err)
	require.Len(t, hist, 2)
	assert.Equal(t, "from the dispatcher", hist[0].Text, "newest first")
	require.NotNil(t, hist[0].DeliveredAt)
	assert.Equal(t, "hook", hist[0].DeliveredVia)

	// A reply is in the history, never pending, and counted for the limit.
	_, err = svc.ReplyFromSession(owner, "s1", "done")
	require.NoError(t, err)
	got, err = svc.ForSession(owner, "s1", "hook")
	require.NoError(t, err)
	assert.Empty(t, got, "a reply is not handed to the session")
	n, err := store.CountReplies(owner, "s1", utc.Now().Add(-time.Minute))
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	hist, err = svc.SessionHistory(owner, "s1", 5)
	require.NoError(t, err)
	assert.Equal(t, agentmsg.KindReply, hist[0].Kind)
}
