//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A message can be taken back until somebody has it, by whichever way.
func TestRecall(t *testing.T) {
	svc, store, ctx := retryService(t, "test_agentmsg_recall", func(m *storage.Mongo) agentmsg.Storage { return m }, utc.Now)
	now := utc.Now()
	type step func(ctx context.Context, m *agentmsg.Message) error
	lease := func(until time.Time) step {
		return func(ctx context.Context, m *agentmsg.Message) error {
			_, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: m.SessionID, For: m.SessionID}, "runner", until, now, 10)
			return err
		}
	}
	settle := func(outcome string) step {
		return func(ctx context.Context, m *agentmsg.Message) error {
			ok, err := store.Settle(ctx, "runner", m.ID, outcome, now)
			assert.True(t, ok)
			return err
		}
	}
	held := lease(now.Add(time.Minute))
	delivered := func(ctx context.Context, m *agentmsg.Message) error {
		return store.MarkDelivered(ctx, []bson.ObjectID{m.ID}, "channel", now)
	}
	seen := func(ctx context.Context, m *agentmsg.Message) error {
		_, err := store.MarkSeen(ctx, m.SessionID, []bson.ObjectID{m.ID}, now)
		return err
	}
	acked := func(ctx context.Context, m *agentmsg.Message) error {
		_, err := store.TakeDirect(ctx, m.SessionID, m.ID, "hook", now)
		return err
	}
	for name, tc := range map[string]struct {
		before []step
		kind   string
		gone   bool
	}{
		"nobody has it":             {nil, agentmsg.KindDirect, true},
		"a runner writes it":        {[]step{held}, agentmsg.KindDirect, false},
		"its runner died":           {[]step{lease(now)}, agentmsg.KindDirect, true},
		"the write failed":          {[]step{held, settle(agentmsg.OutcomeFailed)}, agentmsg.KindDirect, true},
		"the write may have worked": {[]step{held, settle(agentmsg.OutcomeUncertain)}, agentmsg.KindDirect, false},
		"the write worked":          {[]step{held, settle(agentmsg.OutcomeDelivered)}, agentmsg.KindDirect, false},
		"handed out by a channel":   {[]step{delivered}, agentmsg.KindDirect, false},
		"seen":                      {[]step{seen}, agentmsg.KindDirect, false},
		"acknowledged":              {[]step{acked}, agentmsg.KindDirect, false},
		"an answer to the owner":    {nil, agentmsg.KindReply, false},
	} {
		m := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "u1", OwnerID: "u1", SessionID: bson.NewObjectID().Hex(), Kind: tc.kind, Text: "yours", CreatedAt: now, ExpireAt: now.Add(time.Hour)}
		require.NoError(t, store.Insert(ctx, m), name)
		for _, do := range tc.before {
			require.NoError(t, do(ctx, m), name)
		}
		other, err := store.Recall(tenant.Set(ctx, "u2"), m.ID, now)
		require.NoError(t, err)
		assert.False(t, other, "%s: another tenant", name)
		got, err := store.Recall(ctx, m.ID, now)
		require.NoError(t, err, name)
		assert.Equal(t, tc.gone, got, name)
		kept, err := store.FindMessage(ctx, m.ID)
		require.NoError(t, err, "%s: the record stays", name)
		if tc.gone {
			assert.NotNil(t, kept.RecalledAt, name)
		}
	}

	// Taken back while a runner writes it: a write that fails does not queue it again.
	m := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "u1", OwnerID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: "yours", CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	require.NoError(t, store.Insert(ctx, m))
	require.NoError(t, held(ctx, m))
	got, err := store.Recall(ctx, m.ID, now)
	require.NoError(t, err)
	require.False(t, got)
	require.NoError(t, settle(agentmsg.OutcomeFailed)(ctx, m))
	left, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: "a", For: "a"}, "other", now.Add(time.Minute), now, 10)
	require.NoError(t, err)
	assert.Empty(t, left)
	pulled, err := svc.ForSession(ctx, "a", "hook")
	require.NoError(t, err)
	assert.Empty(t, pulled)
	marked, err := store.FindMessage(ctx, m.ID)
	require.NoError(t, err)
	assert.Equal(t, "expired", service.DeliveryState(marked, now), "nobody waits for it")
}

// betweenReads runs then between the read of the queue and what the pull does with it.
type betweenReads struct {
	*storage.Mongo
	then func()
}

func (s *betweenReads) PendingForSession(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	msgs, err := s.Mongo.PendingForSession(ctx, sessionID, limit)
	if s.then != nil {
		s.then()
	}
	return msgs, err
}

// The first of two messages is taken while a hook has read both.
func TestRecall_WhileAChannelPullsIt(t *testing.T) {
	var queue *betweenReads
	svc, store, ctx := retryService(t, "test_agentmsg_recall_pull", func(m *storage.Mongo) agentmsg.Storage {
		queue = &betweenReads{Mongo: m}
		return queue
	}, utc.Now)
	now := utc.Now()
	recall := func(id bson.ObjectID) {
		_, err := store.Recall(ctx, id, now)
		require.NoError(t, err)
	}
	lease := func(id bson.ObjectID) {
		msgs, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: "a", For: "a"}, "runner", now.Add(time.Minute), now, 1)
		require.NoError(t, err)
		require.Len(t, msgs, 1)
		require.Equal(t, id, msgs[0].ID)
	}
	fails := func(id bson.ObjectID) {
		ok, err := store.Settle(ctx, "runner", id, agentmsg.OutcomeFailed, now)
		require.NoError(t, err)
		require.True(t, ok)
	}
	for name, steps := range map[string][]func(bson.ObjectID){
		"recalled":                           {recall},
		"leased, recalled, the write fails":  {lease, recall, fails},
		"leased, the write fails, recalled":  {lease, fails, recall},
		"leased, a runner is writing it":     {lease},
		"leased and recalled, still written": {lease, recall},
	} {
		void, stays := bson.NewObjectID(), bson.NewObjectID()
		for i, id := range []bson.ObjectID{void, stays} {
			require.NoError(t, store.Insert(ctx, &agentmsg.Message{ID: id, TenantID: "u1", OwnerID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: "yours",
				CreatedAt: now.Add(time.Duration(i) * time.Millisecond), ExpireAt: now.Add(time.Hour)}))
		}
		queue.then = func() {
			queue.then = nil
			for _, do := range steps {
				do(void)
			}
		}
		got, err := svc.ForSession(ctx, "a", "hook")
		require.NoError(t, err, name)
		if assert.Len(t, got, 1, name) {
			assert.Equal(t, stays, got[0].ID, name)
		}
	}
}

// The message is taken back between the read and the take of a pull, and its send is repeated:
// the id stays taken, so nothing is shown.
func TestForSession_ARecalledMessageIsNotStoredAgain(t *testing.T) {
	var queue *betweenReads
	svc, store, ctx := retryService(t, "test_agentmsg_replaced", func(m *storage.Mongo) agentmsg.Storage {
		queue = &betweenReads{Mongo: m}
		return queue
	}, utc.Now)
	now := utc.Now()
	message := func(id bson.ObjectID, text string) *agentmsg.Message {
		return &agentmsg.Message{ID: id, TenantID: "u1", OwnerID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: text, CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	}
	id := bson.NewObjectID()
	require.NoError(t, store.Insert(ctx, message(id, "old")))
	queue.then = func() {
		queue.then = nil
		gone, err := store.Recall(ctx, id, now)
		require.NoError(t, err)
		require.True(t, gone)
		require.Error(t, store.Insert(ctx, message(id, "old")))
	}
	for range 2 {
		got, err := svc.ForSession(ctx, "a", "hook")
		require.NoError(t, err)
		assert.Empty(t, got)
	}
}

// secondFails takes one message, then the database is away.
type secondFails struct {
	*storage.Mongo
	took int
}

func (s *secondFails) TakeDirect(ctx context.Context, sessionID string, id bson.ObjectID, via string, at time.Time) (*agentmsg.Message, error) {
	if s.took++; s.took == 2 {
		return nil, errors.New("away")
	}
	return s.Mongo.TakeDirect(ctx, sessionID, id, via, at)
}

func TestForSession_NothingIsLostWhenItFails(t *testing.T) {
	svc, store, ctx := retryService(t, "test_agentmsg_take", func(m *storage.Mongo) agentmsg.Storage { return &secondFails{Mongo: m} }, utc.Now)
	now := utc.Now()
	for i, text := range []string{"one", "two", "three"} {
		require.NoError(t, store.Insert(ctx, &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "u1", OwnerID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: text,
			CreatedAt: now.Add(time.Duration(i) * time.Millisecond), ExpireAt: now.Add(time.Hour)}))
	}
	var texts []string
	for range 2 {
		got, err := svc.ForSession(ctx, "a", "hook")
		require.NoError(t, err)
		for i := range got {
			texts = append(texts, got[i].Text)
		}
	}
	assert.Equal(t, []string{"one", "two", "three"}, texts, "each is shown once")
}
