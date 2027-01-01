//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// firstForwardFails is the real storage that fails to store the first forward.
type firstForwardFails struct {
	*storage.Mongo
	failed bool
}

func (s *firstForwardFails) Insert(ctx context.Context, m *agentmsg.Message) error {
	if m.IsAnswer && !s.failed {
		s.failed = true
		return errors.New("away")
	}
	return s.Mongo.Insert(ctx, m)
}

func retryService(t *testing.T, db string, wrap func(*storage.Mongo) agentmsg.Storage, clock func() time.Time) (*service.Service, *storage.Mongo, context.Context) {
	t.Helper()
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session(db)
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: wrap(store), Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(), Clock: clock,
		Sessions: knownSessions{"a": "u1", "b": "u1"},
	})
	require.NoError(t, err)
	return svc, store, actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "agent"})
}

// firstLinkFails is the real storage that fails to link the first answer.
type firstLinkFails struct {
	*storage.Mongo
	failed bool
}

func (s *firstLinkFails) LinkReply(ctx context.Context, id bson.ObjectID, replyTo string) error {
	if !s.failed {
		s.failed = true
		return errors.New("away")
	}
	return s.Mongo.LinkReply(ctx, id, replyTo)
}

// The answer names no question and its link fails. A new question comes 100 µs
// after the answer, which is the same time in MongoDB. The repeated post still
// ties the answer to the first question.
func TestInbox_RetriedAnswerIsNotTiedToANewerQuestion(t *testing.T) {
	now := utc.Now().Truncate(time.Second)
	svc, store, ctx := retryService(t, "test_agentmsg_reply_same_ms",
		func(m *storage.Mongo) agentmsg.Storage { return &firstLinkFails{Mongo: m} }, func() time.Time { return now })
	first, err := svc.SendFromSession(ctx, "b", "a", "ping")
	require.NoError(t, err)
	now = now.Add(time.Second)
	_, err = svc.ReplyAndForwardOnce(ctx, "b", "pong", "", "retry-0002")
	require.Error(t, err)
	now = now.Add(100 * time.Microsecond)
	_, err = svc.SendFromSession(ctx, "b", "a", "and?")
	require.NoError(t, err)
	_, err = svc.ReplyAndForwardOnce(ctx, "b", "pong", "", "retry-0002")
	require.NoError(t, err)
	toA, err := store.RecentForSession(ctx, "a", 20)
	require.NoError(t, err)
	require.Len(t, toA, 1)
	assert.Equal(t, first.ID.Hex(), toA[0].ReplyTo)
}

// The forward fails once; then the answer is posted again, by several posts at
// the same moment. The asking session gets it once, tied to its question.
func TestInbox_FailedForwardIsStoredOnceByTheRetries(t *testing.T) {
	svc, store, ctx := retryService(t, "test_agentmsg_reply_retry",
		func(m *storage.Mongo) agentmsg.Storage { return &firstForwardFails{Mongo: m} }, utc.Now)
	q, err := svc.SendFromSession(ctx, "b", "a", "ping")
	require.NoError(t, err)
	post := func() error {
		_, perr := svc.ReplyAndForwardOnce(ctx, "b", "pong", q.ID.Hex(), "retry-0001")
		return perr
	}
	require.Error(t, post(), "the relay must hear that the work is not done")
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, post())
		}()
	}
	wg.Wait()
	toA, err := store.RecentForSession(ctx, "a", 20)
	require.NoError(t, err)
	require.Len(t, toA, 1)
	assert.Equal(t, q.ID.Hex(), toA[0].ReplyTo)
	assert.True(t, toA[0].IsAnswer)
	answers, err := store.AnswersTo(ctx, q.ID.Hex(), 20)
	require.NoError(t, err)
	assert.Len(t, answers, 1, "the owner has one copy")
}
