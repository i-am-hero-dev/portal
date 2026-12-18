package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
)

// One member cannot be reached: the delivery says so, and a retry sends to
// that member only, never twice to the ones that got it.
func TestPostAsOwner_PartialDeliveryAndRetry(t *testing.T) {
	e := notifyEnv(t) // members of HERO-1: a, b, d
	e.notes.fail = map[string]bool{idOf("b"): true}
	l, dlv, err := e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "HERO-1", Text: "ship it"})
	require.NoError(t, err)
	assert.Equal(t, model.Delivery{LineID: l.ID.Hex(), Members: 3, Sent: 2, Failed: 1}, *dlv)
	assert.False(t, dlv.Complete())

	e.notes.fail = nil
	dlv, err = e.svc.RetryOwnerLine(ctx1, "HERO-1", l.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, model.Delivery{LineID: l.ID.Hex(), Members: 3, Sent: 3}, *dlv)
	for _, id := range []string{idOf("a"), idOf("b"), idOf("d")} {
		assert.Len(t, e.notes.to(id), 1, "exactly once: %s", id)
	}

	// Nothing is left: another retry sends nothing.
	_, err = e.svc.RetryOwnerLine(ctx1, "HERO-1", l.ID.Hex())
	require.NoError(t, err)
	assert.Len(t, e.notes.got, 3)
}

// When the member list cannot be read the line is kept, nothing is sent,
// and the delivery says the members are unknown, not that there are none.
func TestPostAsOwner_MembersUnknown(t *testing.T) {
	e := notifyEnv(t)
	e.act.err = errors.New("database down")
	l, dlv, err := e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "HERO-1", Text: "ship it"})
	require.NoError(t, err, "the post itself succeeds")
	assert.True(t, dlv.MembersUnknown)
	assert.Zero(t, dlv.Members)
	assert.Empty(t, e.notes.got)
	assert.Len(t, e.store.lines, 1)

	e.act.err = nil
	dlv, err = e.svc.RetryOwnerLine(ctx1, "HERO-1", l.ID.Hex())
	require.NoError(t, err)
	assert.True(t, dlv.Complete())
	assert.Equal(t, 3, dlv.Sent)
}

// Only the owner's lines are delivered in full; a retry of another line, a
// bad id or a hidden room is refused and sends nothing.
func TestRetryOwnerLine_Refusals(t *testing.T) {
	e := notifyEnv(t)
	e.say(t, "HERO-1", "agent line", "", idOf("d"))
	agentLine := e.store.lines[0].ID.Hex()
	sentBefore := len(e.notes.got)
	_, err := e.svc.RetryOwnerLine(ctx1, "HERO-1", agentLine)
	require.Error(t, err)
	_, err = e.svc.RetryOwnerLine(ctx1, "HERO-1", "not-an-id")
	require.Error(t, err)
	_, err = e.svc.RetryOwnerLine(ctx1, "NOPE", agentLine)
	require.Error(t, err)
	_, err = e.svc.RetryOwnerLine(ctx1, "HERO", agentLine) // a line of another room
	require.Error(t, err)
	assert.Len(t, e.notes.got, sentBefore)
}
