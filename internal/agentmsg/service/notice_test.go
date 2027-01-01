package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
)

// A room notification is a plain direct message for the session: after the
// turn (no steer), no sender session, marked with its room.
func TestNotifyRoom_QueuesAPlainDirectMessage(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	require.NoError(t, svc.NotifyRoom(ctx, "B", "you were mentioned in #HERO-12 (by X)", "room #HERO-12", "HERO-12"))
	require.Len(t, store.all, 1)
	m := store.all[0]
	assert.Equal(t, "B", m.SessionID)
	assert.Equal(t, "HERO-12", m.Room)
	assert.Equal(t, agentmsg.KindDirect, m.Kind)
	assert.False(t, m.Steer, "a notification never steers")
	assert.Empty(t, m.FromSession)
	assert.False(t, m.IsAnswer)
}

// The answer to a notification is the owner's: it is stored but never
// forwarded, even when the message somehow carries a sender session.
func TestNotifyRoom_AnswerStaysWithTheOwner(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	require.NoError(t, svc.NotifyRoom(ctx, "B", "read #HERO-12", "room #HERO-12", "HERO-12"))
	q := store.all[0]
	_, err := svc.ReplyAndForward(ctx, "B", "ok", q.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("A"))

	store.all[0].FromSession = "A" // the guard holds on its own
	_, err = svc.ReplyAndForward(ctx, "B", "ok again", q.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("A"))
}

func TestNotifyRoom_Validation(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	assert.Equal(t, 404, errx.HTTPStatus(svc.NotifyRoom(ctx, "nope", "x", "b", "HERO")))
	assert.Equal(t, 422, errx.HTTPStatus(svc.NotifyRoom(ctx, "B", " ", "b", "HERO")))
	assert.Equal(t, 422, errx.HTTPStatus(svc.NotifyRoom(ctx, "B", "x", "b", "")))
	assert.Empty(t, store.all)
}
