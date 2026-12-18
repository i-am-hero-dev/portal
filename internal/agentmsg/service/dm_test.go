package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// dmStore keeps inserted messages and answers RecentForSession from them,
// newest first, like the Mongo store.
type dmStore struct {
	agentmsg.Storage
	all []agentmsg.Message
}

func (s *dmStore) Insert(_ context.Context, m *agentmsg.Message) error {
	s.all = append(s.all, *m)
	return nil
}

func (s *dmStore) RecentForSession(_ context.Context, sid string, limit int) ([]agentmsg.Message, error) {
	var out []agentmsg.Message
	for i := len(s.all) - 1; i >= 0 && len(out) < limit; i-- {
		if s.all[i].SessionID == sid {
			out = append(out, s.all[i])
		}
	}
	return out, nil
}

func (s *dmStore) CountReplies(context.Context, string, time.Time) (int64, error) { return 0, nil }

func (s *dmStore) FindMessage(_ context.Context, id bson.ObjectID) (*agentmsg.Message, error) {
	for i := range s.all {
		if s.all[i].ID == id {
			return &s.all[i], nil
		}
	}
	return nil, errx.NotFound("message not found")
}

func (s *dmStore) AnswersTo(_ context.Context, id string, _ int) ([]agentmsg.Message, error) {
	var out []agentmsg.Message
	for i := range s.all {
		if s.all[i].ReplyTo == id && s.all[i].Kind == agentmsg.KindReply {
			out = append(out, s.all[i])
		}
	}
	return out, nil
}

func (s *dmStore) LinkReply(_ context.Context, id bson.ObjectID, replyTo string) error {
	for i := range s.all {
		if s.all[i].ID == id {
			s.all[i].ReplyTo = replyTo
		}
	}
	return nil
}

func (s *dmStore) CountForwards(_ context.Context, to, from string, _ time.Time) (int64, error) {
	var n int64
	for i := range s.all {
		if m := &s.all[i]; m.SessionID == to && m.FromSession == from && m.IsAnswer {
			n++
		}
	}
	return n, nil
}

// forwardsTo returns the forwarded answers queued for a session.
func (s *dmStore) forwardsTo(sid string) []agentmsg.Message {
	var out []agentmsg.Message
	for i := range s.all {
		if s.all[i].SessionID == sid && s.all[i].IsAnswer {
			out = append(out, s.all[i])
		}
	}
	return out
}

func dmEnv(t *testing.T) (*service.Service, *dmStore, context.Context, *time.Time) {
	t.Helper()
	now := utc.Now()
	store := &dmStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Sessions: fbSessions{
			"A": {SessionID: "A", Machine: "desk-mac"},
			"B": {SessionID: "B", Machine: "laptop"},
			"C": {SessionID: "C", Machine: "desk-mac"},
		},
	})
	require.NoError(t, err)
	return svc, store, tenant.Set(context.Background(), "u1"), &now
}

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
	_, err = svc.SendFromSession(ctx, "Z", "A", "x")
	assert.Equal(t, 404, errx.HTTPStatus(err), "unknown receiver")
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

// ownerWrites stores a direct message from the owner to a session, as the
// Sessions page does (the fake has no channel to check).
func ownerWrites(store *dmStore, sid string, at time.Time) agentmsg.Message {
	m := agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid, Kind: agentmsg.KindDirect, Text: "owner here", CreatedAt: at}
	store.all = append(store.all, m)
	return m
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
