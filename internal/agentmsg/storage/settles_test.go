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
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/pkg/utc"
)

// steps are the messages whose step runs.
type steps struct {
	agentmsg.Assignments
	running []bson.ObjectID
	err     error
}

func (s *steps) Settling(context.Context, []bson.ObjectID, time.Time) ([]bson.ObjectID, error) {
	return s.running, s.err
}

// settling is an inbox whose session "a" has a step and a plain message in its queue.
func settling(t *testing.T, db string, wrap func(*storage.Mongo) agentmsg.Storage) (svc *service.Service, store *storage.Mongo, ctx context.Context, run *steps, step bson.ObjectID) {
	t.Helper()
	var queue agentmsg.Storage
	_, store, ctx = retryService(t, db, func(m *storage.Mongo) agentmsg.Storage { queue = wrap(m); return queue }, utc.Now)
	run, step = &steps{}, bson.NewObjectID()
	run.running = []bson.ObjectID{step}
	svc, err := service.New(service.Config{Storage: queue, Tasks: noTasks{}, Assignments: run, Logger: zap.NewNop(), Sessions: knownSessions{"a": "u1"}})
	require.NoError(t, err)
	now := utc.Now()
	message := func(id bson.ObjectID, text string) *agentmsg.Message {
		return &agentmsg.Message{ID: id, TenantID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: text, CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	}
	require.NoError(t, store.Insert(agentmsg.WithSettles(ctx), message(step, "step")))
	require.NoError(t, store.Insert(ctx, message(bson.NewObjectID(), "plain")))
	return svc, store, ctx, run, step
}

type noTasks struct{ agentmsg.TaskReader }

func texts(msgs []agentmsg.Message) (out []string) {
	for i := range msgs {
		out = append(out, msgs[i].Text)
	}
	return out
}

// The step ends after the hook has read its queue.
func TestForSession_TheStepEndsMeanwhile(t *testing.T) {
	var queue *betweenReads
	svc, _, ctx, run, _ := settling(t, "test_agentmsg_step_ends", func(m *storage.Mongo) agentmsg.Storage {
		queue = &betweenReads{Mongo: m}
		return queue
	})
	queue.then = func() { run.running = nil }
	for _, want := range [][]string{{"plain"}, nil} {
		got, err := svc.ForSession(ctx, "a", service.ViaHook)
		require.NoError(t, err)
		assert.Equal(t, want, texts(got))
	}
}

// The tasks cannot be read: the step waits, the other message does not.
func TestTake_TheTasksAreAway(t *testing.T) {
	for name, take := range map[string]func(*service.Service, context.Context) ([]agentmsg.Message, error){
		"hook": func(s *service.Service, ctx context.Context) ([]agentmsg.Message, error) {
			return s.ForSession(ctx, "a", service.ViaHook)
		},
		"runner": func(s *service.Service, ctx context.Context) ([]agentmsg.Message, error) {
			leased, err := s.LeaseForSessions(ctx, "runner", "", []string{"a"}, time.Minute)
			var out []agentmsg.Message
			for i := range leased {
				out = append(out, leased[i].Message)
			}
			return out, err
		},
	} {
		svc, _, ctx, run, _ := settling(t, "test_agentmsg_steps_away_"+name, func(m *storage.Mongo) agentmsg.Storage { return m })
		run.err = errors.New("away")
		for _, want := range [][]string{{"plain"}, {"step"}, nil} {
			got, err := take(svc, ctx)
			require.NoError(t, err, name)
			assert.Equal(t, want, texts(got), name)
			run.err = nil
		}
	}
}

// Only the one that has the message gives it back.
func TestGiveBack(t *testing.T) {
	_, store, ctx, _, step := settling(t, "test_agentmsg_give_back", func(m *storage.Mongo) agentmsg.Storage { return m })
	now := utc.Now()
	lease := func(owner string, until time.Time) *agentmsg.Message {
		got, err := store.Lease(ctx, agentmsg.LeaseScope{SessionID: "a", For: "a"}, owner, until, now, 1)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, step, got[0].ID)
		return &got[0]
	}
	stored := func() *agentmsg.Message {
		m, err := store.FindMessage(ctx, step)
		require.NoError(t, err)
		return m
	}
	late := lease("one", now) // its lease is over at once
	lease("two", now.Add(time.Minute))
	require.NoError(t, store.GiveBack(ctx, late, true, now))
	assert.Equal(t, "two", stored().LeaseOwner)
	assert.Nil(t, stored().RecalledAt)

	require.NoError(t, store.GiveBack(ctx, stored(), false, now))
	taken, err := store.TakeDirect(ctx, "a", step, service.ViaHook, now)
	require.NoError(t, err)
	require.NotNil(t, taken, "it waited for the next one")
	require.NoError(t, store.GiveBack(ctx, late, true, now), "another took it since")
	assert.NotNil(t, stored().AckAt)
	_, err = store.MarkSeen(ctx, "a", []bson.ObjectID{step}, now)
	require.NoError(t, err)
	require.NoError(t, store.GiveBack(ctx, taken, true, now))
	assert.Equal(t, "seen", service.DeliveryState(stored(), now))
}

// A message that its session never got is no question that waits for an answer.
func TestInbox_ARecalledMessageIsNotAnswered(t *testing.T) {
	svc, store, ctx := retryService(t, "test_agentmsg_recalled_answer", func(m *storage.Mongo) agentmsg.Storage { return m }, utc.Now)
	now := utc.Now().Add(-time.Minute)
	void := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "u1", SessionID: "a", Kind: agentmsg.KindDirect, Text: "step", CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	require.NoError(t, store.Insert(ctx, void))
	require.NoError(t, store.GiveBack(ctx, void, true, now))
	asked, err := svc.SendFromSession(ctx, "a", "b", "ping")
	require.NoError(t, err)
	time.Sleep(2 * time.Millisecond) // an answer of the same millisecond is no answer
	_, err = svc.ReplyAndForwardOnce(ctx, "a", "pong", "", "retry-0003")
	require.NoError(t, err)
	got, err := store.RecentForSession(ctx, "b", 5)
	require.NoError(t, err)
	require.Len(t, got, 1, "only one sender waits")
	assert.Equal(t, asked.ID.Hex(), got[0].ReplyTo)
}
