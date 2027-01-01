package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// insertOnly is the storage of a message that is only inserted.
type insertOnly struct {
	agentmsg.Storage
	inserted []agentmsg.Message
}

func (s *insertOnly) Insert(_ context.Context, m *agentmsg.Message) error {
	s.inserted = append(s.inserted, *m)
	return nil
}

func (s *insertOnly) CountReplies(_ context.Context, sid string, since time.Time) (int64, error) {
	var n int64
	for i := range s.inserted {
		m := &s.inserted[i]
		if m.SessionID == sid && m.Kind == agentmsg.KindReply && !m.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

// noTasks is the task reader of a service that never reads tasks here.
type noTasks struct{ agentmsg.TaskReader }

// sessions serves fixed session documents by id.
type sessions map[string]*eventmodel.Session

func (s sessions) FindSession(_ context.Context, id string) (*eventmodel.Session, error) {
	if sess, ok := s[id]; ok {
		return sess, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

func (sessions) FindMCPSession(context.Context, string) (*eventmodel.Session, error) {
	return nil, agentevent.ErrSessionNotFound
}

// Only a session with a live channel can be sent a message: without one the
// text would sit in the queue and nobody would ever read it.
func TestSendToSession_RequiresLiveChannel(t *testing.T) {
	now := utc.Now()
	fresh, stale := now.Add(-5*time.Second), now.Add(-5*time.Minute)
	store := &insertOnly{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: noTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Sessions: sessions{
			"live":  {SessionID: "live", ChannelSeenAt: &fresh},
			"stale": {SessionID: "stale", ChannelSeenAt: &stale},
			"never": {SessionID: "never"},
		},
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")

	m, err := svc.SendToSession(ctx, "live", "go on", "")
	require.NoError(t, err)
	assert.Equal(t, "go on", m.Text)
	require.Len(t, store.inserted, 1)

	for id, want := range map[string]string{
		"stale": "session stale cannot be reached: its channel on its computer has been silent for 5 min",
		"never": "session never has no iamhero channel: it cannot receive messages until it is restarted with the channel",
	} {
		_, err = svc.SendToSession(ctx, id, "go on", "")
		require.Error(t, err, id)
		assert.Equal(t, 409, errx.HTTPStatus(err), id)
		assert.Contains(t, err.Error(), want)
	}
	assert.Len(t, store.inserted, 1, "nothing was queued for a session without a channel")

	_, err = svc.SendToSession(ctx, "unknown", "go on", "")
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

// A reply is stored on the session's feed already acked (never handed back
// to the session) and needs no live channel; an unknown session or empty
// text is refused and nothing is stored.
func TestReplyFromSession_StoredAckedOnTheFeed(t *testing.T) {
	now := utc.Now()
	store := &insertOnly{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: noTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Sessions: sessions{"s1": {SessionID: "s1"}},
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")

	m, err := svc.ReplyFromSession(ctx, "s1", "  tests pass  ")
	require.NoError(t, err)
	require.Len(t, store.inserted, 1)
	got := store.inserted[0]
	assert.Equal(t, agentmsg.KindReply, got.Kind)
	assert.Equal(t, "s1", got.SessionID)
	assert.Equal(t, "tests pass", got.Text)
	require.NotNil(t, got.AckAt, "acked at once, so it is never pending for the session")
	assert.Equal(t, m.ID, got.ID)

	_, err = svc.ReplyFromSession(ctx, "unknown", "hi")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	_, err = svc.ReplyFromSession(ctx, "s1", "   ")
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Len(t, store.inserted, 1, "nothing stored for a refused reply")
}

// A looping agent cannot flood the page: the 31st reply within 10 minutes
// is refused; once the window has passed, replies go through again.
func TestReplyFromSession_Limit(t *testing.T) {
	now := utc.Now()
	clock := now
	store := &insertOnly{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: noTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return clock },
		Sessions: sessions{"s1": {SessionID: "s1"}},
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	for i := 0; i < agentmsg.MaxReplies; i++ {
		_, err = svc.ReplyFromSession(ctx, "s1", "ok")
		require.NoError(t, err)
	}
	_, err = svc.ReplyFromSession(ctx, "s1", "one more")
	assert.Equal(t, 429, errx.HTTPStatus(err))
	assert.Len(t, store.inserted, agentmsg.MaxReplies)

	clock = now.Add(agentmsg.ReplyWindow + time.Second)
	_, err = svc.ReplyFromSession(ctx, "s1", "later")
	require.NoError(t, err)
}

// An ended session is refused for every sender, whatever lookup the caller
// did first: nothing is queued that nobody would read.
func TestSendToSession_EndedSessionRefused(t *testing.T) {
	now := utc.Now()
	fresh := now.Add(-5 * time.Second)
	store := &insertOnly{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: noTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Sessions: sessions{
			"gone": {SessionID: "gone", ChannelSeenAt: &fresh, Closed: true},
			"me":   {SessionID: "me", ChannelSeenAt: &fresh},
		},
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	_, err = svc.SendToSession(ctx, "gone", "x", "")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "session gone has ended")
	_, err = svc.SendFromSession(ctx, "gone", "me", "x")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Empty(t, store.inserted)
}

// An open session its runner cannot reach is refused on both paths, at once and
// with the runner's reason.
func TestSend_UndeliverableSessionNamesTheReason(t *testing.T) {
	now := utc.Now()
	fresh := now.Add(-5 * time.Second)
	store := &insertOnly{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: noTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Sessions: sessions{
			"stuck": {SessionID: "stuck", ChannelSeenAt: &fresh, LastEventAt: fresh, DeliveryProblem: "its thread does not open"},
			"me":    {SessionID: "me", ChannelSeenAt: &fresh},
		},
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	_, err = svc.SendToSession(ctx, "stuck", "x", "")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "its thread does not open")
	_, err = svc.SendFromSession(ctx, "stuck", "me", "x")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "its thread does not open")
	assert.Empty(t, store.inserted)
}

// A session no runner has listed lately (and no channel polls for) is
// refused for session-to-session messages too, not only for the owner's.
func TestSendFromSession_StaleTargetRefused(t *testing.T) {
	now := utc.Now()
	fresh, stale := now.Add(-5*time.Second), now.Add(-5*time.Minute)
	store := &insertOnly{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: noTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Sessions: sessions{
			"old": {SessionID: "old", ChannelSeenAt: &stale},
			"me":  {SessionID: "me", ChannelSeenAt: &fresh},
		},
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	_, err = svc.SendFromSession(ctx, "old", "me", "x")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "session old cannot be reached")
	assert.Contains(t, err.Error(), "It may be open or closed")
	assert.Empty(t, store.inserted)
}
