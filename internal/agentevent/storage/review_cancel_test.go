//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// cancelling is a store of its own database whose requests can be cancelled right
// after they stored a review or a claim.
type cancelling struct {
	*storage.MongoStorage
	db    *mongo.Database
	after func()
}

func newCancelling(t *testing.T) *cancelling {
	t.Helper()
	c := &cancelling{}
	name := dockermongo.OwnDatabase(t).Collection("x").Database().Name()
	client, err := mongo.Connect(options.Client().ApplyURI(dockermongo.SharedURI(t)).SetMonitor(&event.CommandMonitor{
		Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if c.after != nil && (e.CommandName == "insert" || e.CommandName == "update" && e.Reply.Lookup("upserted").Type != 0) {
				c.after()
			}
		},
	}))
	require.NoError(t, err)
	c.db = client.Database(name)
	t.Cleanup(func() { assert.NoError(t, client.Disconnect(context.Background())) })
	c.MongoStorage = storage.NewMongoStorage(mg.NewSessionFromClient(client, c.db.Name()))
	return c
}

// writes are the two ways a session gets time on a task.
func (c *cancelling) writes() map[string]func(ctx context.Context, sid string, b model.Binding) error {
	return map[string]func(ctx context.Context, sid string, b model.Binding) error{
		"a review": func(ctx context.Context, sid string, b model.Binding) error {
			return c.AddReviewInterval(ctx, sid, b, base.Add(10*time.Minute), base.Add(20*time.Minute))
		},
		"a claim": func(ctx context.Context, sid string, b model.Binding) error {
			return c.BindInterval(ctx, sid, b, base.Add(11*time.Minute))
		},
	}
}

// cancelled runs the write in a request that ends right after the first step of
// it was stored, and leaves the session with want intervals.
func (c *cancelling) cancelled(ctx context.Context, t *testing.T, write func(context.Context, string, model.Binding) error, sid string, b model.Binding, want int64) {
	t.Helper()
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	c.after = cancel
	err := write(request, sid, b)
	c.after = nil
	require.ErrorIs(t, request.Err(), context.Canceled)
	require.NoError(t, err)
	stored, err := c.db.Collection("agent_session_tasks").CountDocuments(ctx, bson.D{{Key: "sessionID", Value: sid}})
	require.NoError(t, err)
	require.Equal(t, want, stored)
}

// The only verdict or claim of a session, and no upload follows it: its usage is
// kept, and the waiter sees that the hours of a review are to be summed again.
func TestMongoStorage_ACancelledRequestKeepsTheUsage(t *testing.T) {
	t.Parallel()
	store := newCancelling(t)
	ctx := tenant.Set(context.Background(), "u1")
	for name, write := range store.writes() {
		task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
		tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: mapTasks{task.Key: task}, Logger: zap.NewNop()})
		require.NoError(t, err)
		sid, none := "codex-first "+name, 0
		usage := []model.UsageInput{{At: base.Add(11 * time.Minute).Format(time.RFC3339), Model: "gpt-6.3-astra", In: 1000, Out: 100}}
		_, err = tr.Save(ctx, &model.TranscriptInput{SessionID: sid, UsageOnly: true, Usage: &usage, UsageDropped: &none}, "mac")
		require.NoError(t, err)
		doc, err := store.FindTranscript(ctx, sid)
		require.NoError(t, err)
		require.NotNil(t, doc.ExpireAt, "nothing needs it yet")
		summed := doc.UpdatedAt.Add(time.Millisecond)
		time.Sleep(5 * time.Millisecond)

		store.cancelled(ctx, t, write, sid, model.Binding{TaskID: task.ID, TaskKey: task.Key}, 1)

		doc, err = store.FindTranscript(ctx, sid)
		require.NoError(t, err)
		assert.Nil(t, doc.ExpireAt, name)
		if name != "a review" {
			continue // the work after a claim is uploaded, and summed then
		}
		changed, err := store.UsageChanged(ctx, summed, time.Time{})
		require.NoError(t, err)
		sessions := make([]string, 0, len(changed))
		for i := range changed {
			sessions = append(sessions, changed[i].SessionID)
		}
		assert.Contains(t, sessions, sid)
	}
}

// The request is cancelled right after a second review or a claim was stored:
// the answer is on one task all the same.
func TestMongoStorage_ACancelledRequestIsPaidOnce(t *testing.T) {
	t.Parallel()
	store := newCancelling(t)
	ctx := tenant.Set(context.Background(), "u1")
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }

	for name, second := range store.writes() {
		one, two := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}, &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}
		tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: mapTasks{one.Key: one, two.Key: two}, Logger: zap.NewNop()})
		require.NoError(t, err)
		sid, none := "codex-"+name, 0
		usage := []model.UsageInput{{At: at(11).Format(time.RFC3339), Model: "gpt-6.3-astra", In: 1000, Out: 100}}
		_, err = tr.Save(ctx, &model.TranscriptInput{SessionID: sid, UsageOnly: true, Usage: &usage, UsageDropped: &none}, "mac")
		require.NoError(t, err)
		require.NoError(t, store.AddReviewInterval(ctx, sid, model.Binding{TaskID: one.ID, TaskKey: one.Key}, at(10), at(20)))

		store.cancelled(ctx, t, second, sid, model.Binding{TaskID: two.ID, TaskKey: two.Key}, 2)

		sums, err := tr.UsageForTasks(ctx, []bson.ObjectID{one.ID, two.ID})
		require.NoError(t, err)
		answers, usd := 0, 0.0
		for _, s := range sums {
			for _, m := range s.Models {
				answers, usd = answers+m.Answers, usd+m.USD
			}
		}
		assert.Equal(t, 1, answers, name)
		assert.InDelta(t, 0.012, usd, 1e-9, name)
		alone, err := tr.UsageForTasks(ctx, []bson.ObjectID{two.ID})
		require.NoError(t, err)
		assert.Equal(t, sums[two.ID], alone[two.ID], "%s: read alone or with the other task", name)
		hours, err := store.HoursOfSession(ctx, sid)
		require.NoError(t, err)
		summed := 0.0
		for _, h := range hours {
			summed += h.USD
		}
		assert.InDelta(t, 0.012, summed, 1e-9, name)
	}
}
