package service_test

import (
	"context"
	"testing"
	"time"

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
	polled := now.Add(-5 * time.Second) // each machine's runner leased just now
	store := &dmStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{}, Logger: zap.NewNop(),
		Clock: func() time.Time { now = now.Add(time.Millisecond); return now }, // an answer is later than its question
		Sessions: fbSessions{
			"A": {SessionID: "A", Machine: "desk-mac", ChannelSeenAt: &polled},
			"B": {SessionID: "B", Machine: "laptop", ChannelSeenAt: &polled},
			"C": {SessionID: "C", Machine: "desk-mac", ChannelSeenAt: &polled},
		},
	})
	require.NoError(t, err)
	return svc, store, tenant.Set(context.Background(), "u1"), &now
}

// ownerWrites stores a direct message from the owner to a session, as the
// Sessions page does (the fake has no channel to check).
func ownerWrites(store *dmStore, sid string, at time.Time) agentmsg.Message {
	m := agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid, Kind: agentmsg.KindDirect, Text: "owner here", CreatedAt: at}
	store.all = append(store.all, m)
	return m
}
