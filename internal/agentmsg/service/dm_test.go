package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/pkg/errx"
)

// A writes to B; B's answer is stored for the owner and queued for A,
// marked as an answer.
func TestDM_AnswerGoesBackToTheSendingSession(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	m, err := svc.SendFromSession(ctx, "B", "A", "what is your doctor output?")
	require.NoError(t, err)
	assert.Contains(t, m.Text, "[from session A on desk-mac to you (session B);")
	assert.Contains(t, m.Text, "your reply goes back to it by itself")
	assert.Contains(t, m.Text, "its session_id is B, never A")
	assert.NotContains(t, m.Text, "SendMessage or reply_to_owner", "no open invitation to reply_to_owner")

	_, err = svc.ReplyAndForward(ctx, "B", "session relay ok", "")
	require.NoError(t, err)
	back := store.forwardsTo("A")
	require.Len(t, back, 1)
	assert.Equal(t, "B", back[0].FromSession)
	assert.Contains(t, back[0].Text, "[answer from session B on laptop to your message "+m.ID.Hex())
	assert.Contains(t, back[0].Text, "session relay ok")
}

// A and C both wait on B. With in_reply_to each answer reaches its own
// asker; without it the answer is ambiguous and stays the owner's.
func TestDM_TwoAskersRouteByInReplyTo(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	fromA, err := svc.SendFromSession(ctx, "B", "A", "q from A")
	require.NoError(t, err)
	fromC, err := svc.SendFromSession(ctx, "B", "C", "q from C")
	require.NoError(t, err)

	_, err = svc.ReplyAndForward(ctx, "B", "no id", "")
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("A"))
	assert.Empty(t, store.forwardsTo("C"))

	_, err = svc.ReplyAndForward(ctx, "B", "for A", fromA.ID.Hex())
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "B", "for C", fromC.ID.Hex())
	require.NoError(t, err)
	require.Len(t, store.forwardsTo("A"), 1)
	require.Len(t, store.forwardsTo("C"), 1)
	assert.Contains(t, store.forwardsTo("A")[0].Text, "for A")
	assert.Contains(t, store.forwardsTo("C")[0].Text, "for C")
}

// Two agents that answer every message do not loop: an answer to a
// forwarded answer stays the owner's.
func TestDM_AnswerToAnswerIsNotForwarded(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	_, err := svc.SendFromSession(ctx, "B", "A", "hi")
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "B", "hello", "")
	require.NoError(t, err)
	ans := store.forwardsTo("A")
	require.Len(t, ans, 1)
	_, err = svc.ReplyAndForward(ctx, "A", "auto answer", ans[0].ID.Hex())
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "A", "auto answer 2", "")
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("B"))
}

// The pair limit stops forwarding after MaxForwardsPerPair answers.
func TestDM_PairLimit(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	for i := 0; i < service.MaxForwardsPerPair+2; i++ {
		q, err := svc.SendFromSession(ctx, "B", "A", "q")
		require.NoError(t, err)
		_, err = svc.ReplyAndForward(ctx, "B", "a", q.ID.Hex())
		require.NoError(t, err)
	}
	assert.Len(t, store.forwardsTo("A"), service.MaxForwardsPerPair)
}

// When the owner wrote last, or the session message is old, the answer is
// the owner's only.
func TestDM_OwnerOrOldMessagesAreNotForwarded(t *testing.T) {
	svc, store, ctx, now := dmEnv(t)
	_, err := svc.SendFromSession(ctx, "B", "A", "hi")
	require.NoError(t, err)
	store.all = append(store.all, agentmsg.Message{ID: bson.NewObjectID(), SessionID: "B", Kind: agentmsg.KindDirect, Text: "owner here", CreatedAt: *now})
	_, err = svc.ReplyAndForward(ctx, "B", "to the owner", "")
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("A"), "the owner wrote last")

	svc2, store2, ctx2, now2 := dmEnv(t)
	q, err := svc2.SendFromSession(ctx2, "B", "A", "hi")
	require.NoError(t, err)
	store2.all[0].CreatedAt = now2.Add(-service.DMReplyWindow - time.Minute)
	_, err = svc2.ReplyAndForward(ctx2, "B", "late", q.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, store2.forwardsTo("A"), "the question is too old")
}

// Unknown sessions (another tenant's id looks the same) and self-messages
// are refused.
func TestDM_Refusals(t *testing.T) {
	svc, _, ctx, _ := dmEnv(t)
	_, err := svc.SendFromSession(ctx, "B", "Z", "x")
	assert.Equal(t, 404, errx.HTTPStatus(err), "unknown sender")
	assert.ErrorContains(t, err, "from_session_id")
	_, err = svc.SendFromSession(ctx, "Z", "A", "x")
	assert.Equal(t, 404, errx.HTTPStatus(err), "unknown receiver")
	assert.NotContains(t, err.Error(), "from_session_id")
	_, err = svc.SendFromSession(ctx, "A", "A", "x")
	require.Error(t, err)
}

// The sender looks up its message by id and finds the forwarded answer.
func TestDM_MessageStatusShowsTheAnswer(t *testing.T) {
	svc, _, ctx, now := dmEnv(t)
	q, err := svc.SendFromSession(ctx, "B", "A", "ping")
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "B", "pong", q.ID.Hex())
	require.NoError(t, err)

	m, answers, err := svc.MessageStatus(ctx, q.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "queued", service.DeliveryState(m, *now))
	require.Len(t, answers, 1)
	assert.Contains(t, answers[0].Text, "pong")
	assert.Equal(t, q.ID.Hex(), answers[0].ReplyTo)

	_, _, err = svc.MessageStatus(ctx, "nope")
	assert.Equal(t, 422, errx.HTTPStatus(err))
}

// A message nobody took within the hour is expired, for good; one already
// handed over keeps its state.
func TestDM_UndeliveredMessageExpires(t *testing.T) {
	_, _, _, now := dmEnv(t)
	m := &agentmsg.Message{CreatedAt: now.Add(-agentmsg.DirectTTL)}
	assert.Equal(t, "expired", service.DeliveryState(m, *now))
	m.CreatedAt = now.Add(-agentmsg.DirectTTL + time.Minute)
	assert.Equal(t, "queued", service.DeliveryState(m, *now))
	m.CreatedAt, m.DeliveredAt = now.Add(-2*agentmsg.DirectTTL), now
	assert.Equal(t, "delivered", service.DeliveryState(m, *now))
}

// Owner writes B, then C writes B; B answers without naming a message. Two
// senders wait (the owner counts), so the answer is the owner's only and C
// gets nothing.
func TestDM_OwnerThenSessionThenUnnamedAnswerIsNotForwarded(t *testing.T) {
	svc, store, ctx, now := dmEnv(t)
	ownerWrites(store, "B", *now)
	_, err := svc.SendFromSession(ctx, "B", "C", "q from C")
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, "B", "for the owner", "")
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("C"))
}

// An answer to the owner's message is tied to it, named or not, and shows
// in MessageStatus; nothing is forwarded.
func TestDM_AnswerToOwnerMessageIsLinked(t *testing.T) {
	svc, store, ctx, now := dmEnv(t)
	q := ownerWrites(store, "B", *now)
	_, err := svc.ReplyAndForward(ctx, "B", "named", q.ID.Hex())
	require.NoError(t, err)
	q2 := ownerWrites(store, "B", *now)
	_, err = svc.ReplyAndForward(ctx, "B", "unnamed", "")
	require.NoError(t, err)

	_, answers, err := svc.MessageStatus(ctx, q.ID.Hex())
	require.NoError(t, err)
	require.Len(t, answers, 1)
	assert.Equal(t, "named", answers[0].Text)
	_, answers, err = svc.MessageStatus(ctx, q2.ID.Hex())
	require.NoError(t, err)
	require.Len(t, answers, 1)
	assert.Equal(t, "unnamed", answers[0].Text)
	assert.Empty(t, store.forwardsTo(""))
}

// "!steer " typed by a session is read before the header is added: the
// message keeps the request apart and the text loses the prefix.
func TestDM_SteerRequestSurvivesTheHeader(t *testing.T) {
	svc, _, ctx, _ := dmEnv(t)
	m, err := svc.SendFromSession(ctx, "B", "A", "!steer look at the failing test")
	require.NoError(t, err)
	assert.True(t, m.Steer)
	assert.True(t, strings.HasPrefix(m.Text, "[from session A on desk-mac to you"))
	assert.True(t, strings.HasSuffix(m.Text, "\nlook at the failing test"))
	assert.Equal(t, "A", m.FromSession)

	plain, err := svc.SendFromSession(ctx, "B", "A", "no steer here")
	require.NoError(t, err)
	assert.False(t, plain.Steer)
}

// A waited before C wrote a full page of messages: without in_reply_to the
// scan cannot see past them, so it does not conclude "one sender" and the
// answer stays the owner's.
func TestDM_FullPageWithoutBoundaryIsNotForwarded(t *testing.T) {
	svc, store, ctx, _ := dmEnv(t)
	_, err := svc.SendFromSession(ctx, "B", "A", "q from A")
	require.NoError(t, err)
	for i := 0; i < 19; i++ {
		_, err = svc.SendFromSession(ctx, "B", "C", "q from C")
		require.NoError(t, err)
	}
	_, err = svc.ReplyAndForward(ctx, "B", "for A", "")
	require.NoError(t, err)
	assert.Empty(t, store.forwardsTo("C"))
	assert.Empty(t, store.forwardsTo("A"))
}
