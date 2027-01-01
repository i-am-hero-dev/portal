package service_test

import (
	"context"
	"errors"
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

// failingStore fails the next forwards or links, as a database that is away
// for a moment, and keeps reply ids like the Mongo store.
type failingStore struct {
	dmStore
	forwards, links int
}

var errAway = errors.New("database is away")

func (s *failingStore) Insert(ctx context.Context, m *agentmsg.Message) error {
	if m.IsAnswer && s.forwards > 0 {
		s.forwards--
		return errAway
	}
	if m.Kind == agentmsg.KindReply {
		m.ReplyID = agentmsg.ReplyIDFrom(ctx)
	}
	return s.dmStore.Insert(ctx, m)
}

func (s *failingStore) LinkReply(ctx context.Context, id bson.ObjectID, replyTo string) error {
	if s.links > 0 {
		s.links--
		return errAway
	}
	return s.dmStore.LinkReply(ctx, id, replyTo)
}

func (s *failingStore) FindByReplyID(_ context.Context, sid, replyID string) (*agentmsg.Message, error) {
	for i := range s.all {
		if s.all[i].SessionID == sid && s.all[i].ReplyID == replyID {
			m := s.all[i]
			return &m, nil
		}
	}
	return nil, errx.NotFound("reply not found")
}

func (s *failingStore) replies(sid string) (out []agentmsg.Message) {
	for i := range s.all {
		if s.all[i].SessionID == sid && s.all[i].Kind == agentmsg.KindReply {
			out = append(out, s.all[i])
		}
	}
	return out
}

func retryEnv(t *testing.T) (*service.Service, *failingStore, fbSessions, context.Context, *time.Time) {
	t.Helper()
	now := utc.Now()
	polled := now.Add(-5 * time.Second)
	store := &failingStore{}
	sessions := fbSessions{
		"A": {SessionID: "A", Machine: "desk-mac", ChannelSeenAt: &polled},
		"B": {SessionID: "B", Machine: "laptop", ChannelSeenAt: &polled},
		"C": {SessionID: "C", Machine: "desk-mac", ChannelSeenAt: &polled},
	}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now }, Sessions: sessions,
	})
	require.NoError(t, err)
	return svc, store, sessions, tenant.Set(context.Background(), "u1"), &now
}

// The link or the forward fails once: the relay hears of it, and its next post
// of the same answer finishes the work, once.
func TestReply_FailedStepIsDoneByTheNextPost(t *testing.T) {
	for name, fail := range map[string]func(*failingStore){
		"forward": func(s *failingStore) { s.forwards = 1 },
		"link":    func(s *failingStore) { s.links = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			svc, store, _, ctx, _ := retryEnv(t)
			q, err := svc.SendFromSession(ctx, "B", "A", "ping")
			require.NoError(t, err)
			fail(store)
			_, err = svc.ReplyAndForwardOnce(ctx, "B", "pong", q.ID.Hex(), "reply-0001")
			require.ErrorIs(t, err, errAway)
			require.Empty(t, store.forwardsTo("A"))
			for range 3 {
				_, err = svc.ReplyAndForwardOnce(ctx, "B", "pong", q.ID.Hex(), "reply-0001")
				require.NoError(t, err)
			}
			back := store.forwardsTo("A")
			require.Len(t, back, 1)
			assert.Equal(t, q.ID.Hex(), back[0].ReplyTo)
			assert.Contains(t, back[0].Text, "pong")
			mine := store.replies("B")
			require.Len(t, mine, 1, "the owner has one copy")
			assert.Equal(t, q.ID.Hex(), mine[0].ReplyTo)
		})
	}
}

// Between the two posts the session got another message and gave another
// answer, and the reply window ended. The answer names no question, and still
// goes to who had asked when it was given.
func TestReply_NextPostLooksAtTheTimeOfTheAnswer(t *testing.T) {
	svc, store, _, ctx, now := retryEnv(t)
	asked, err := svc.SendFromSession(ctx, "B", "A", "ping")
	require.NoError(t, err)
	store.links = 1
	*now = now.Add(service.DMReplyWindow - time.Minute)
	_, err = svc.ReplyAndForwardOnce(ctx, "B", "pong", "", "reply-0001")
	require.ErrorIs(t, err, errAway)
	// At once, in the same millisecond as the answer.
	same := agentmsg.Message{ID: bson.ObjectID{1}, // made by another process: the ids do not follow the time
		SessionID: "B", FromSession: "A", Kind: agentmsg.KindDirect, Text: "and?", CreatedAt: *now}
	require.NoError(t, store.Insert(ctx, &same))
	*now = now.Add(2 * time.Minute)
	q := agentmsg.Message{ID: bson.NewObjectID(), SessionID: "B", FromSession: "C", Kind: agentmsg.KindDirect, Text: "other", CreatedAt: *now}
	require.NoError(t, store.Insert(ctx, &q))
	_, err = svc.ReplyAndForwardOnce(ctx, "B", "for C", q.ID.Hex(), "reply-0002")
	require.NoError(t, err)
	_, err = svc.ReplyAndForwardOnce(ctx, "B", "pong", "", "reply-0001")
	require.NoError(t, err)
	require.Len(t, store.forwardsTo("A"), 1)
	assert.Contains(t, store.forwardsTo("A")[0].Text, "pong")
	assert.Equal(t, asked.ID.Hex(), store.forwardsTo("A")[0].ReplyTo)
	require.Len(t, store.forwardsTo("C"), 1)
	assert.Contains(t, store.forwardsTo("C")[0].Text, "for C")
}

// What another post cannot change, or would do twice, is not an error.
func TestReply_NoErrorWhenAnotherPostDoesNotHelp(t *testing.T) {
	t.Run("the asking session has ended", func(t *testing.T) {
		svc, store, sessions, ctx, _ := retryEnv(t)
		q, err := svc.SendFromSession(ctx, "B", "A", "ping")
		require.NoError(t, err)
		sessions["A"].Closed = true
		_, err = svc.ReplyAndForwardOnce(ctx, "B", "pong", q.ID.Hex(), "reply-0001")
		require.NoError(t, err)
		assert.Len(t, store.replies("B"), 1)
	})
	t.Run("no reply id", func(t *testing.T) {
		svc, store, _, ctx, _ := retryEnv(t)
		q, err := svc.SendFromSession(ctx, "B", "A", "ping")
		require.NoError(t, err)
		store.forwards = 1
		_, err = svc.ReplyAndForward(ctx, "B", "pong", q.ID.Hex())
		require.NoError(t, err)
		assert.Len(t, store.replies("B"), 1)
	})
}
