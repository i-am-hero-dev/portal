//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// A session-to-session message is found by its id with the answer that
// came back; another tenant sees neither.
func TestInbox_MessageStatusFindsAnswers(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentmsg_answers")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: knownSessions{"a": "u1", "b": "u1"},
	})
	require.NoError(t, err)
	ctx := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "agent"})

	q, err := svc.SendFromSession(ctx, "b", "a", "ping")
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "b", "pong", q.ID.Hex())
	require.NoError(t, err)

	m, answers, err := svc.MessageStatus(ctx, q.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "b", m.SessionID)
	require.Len(t, answers, 1)
	assert.Equal(t, "b", answers[0].SessionID, "the answering session's own copy")
	assert.Equal(t, "pong", answers[0].Text)

	// An answer to the owner's message, named by in_reply_to, is tied too.
	owner := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "u1", Type: actor.TypeUser})
	om, err := svc.SendToSession(owner, "b", "status?", "")
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "b", "all green", om.ID.Hex())
	require.NoError(t, err)
	_, answers, err = svc.MessageStatus(ctx, om.ID.Hex())
	require.NoError(t, err)
	require.Len(t, answers, 1)
	assert.Equal(t, "all green", answers[0].Text)

	other := tenant.Set(context.Background(), "u2")
	_, _, err = svc.MessageStatus(other, q.ID.Hex())
	assert.Equal(t, 404, errx.HTTPStatus(err))
}
