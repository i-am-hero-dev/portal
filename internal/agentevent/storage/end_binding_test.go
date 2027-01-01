//go:build integration

package storage_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A release ends only the binding and the interval that it saw: a session that
// claimed the task again in between keeps the new ones.
func TestEndBinding_LeavesWhatANewerClaimMade(t *testing.T) {
	store := storage.NewMongoStorage(dockermongo.PackageDatabase(t))
	ctx := tenant.Set(t.Context(), "tenant-"+bson.NewObjectID().Hex())
	require.NoError(t, store.EnsureIndexes(ctx))
	now := utc.Now().Truncate(time.Millisecond)
	task := bson.NewObjectID()
	bind := func() {
		b := model.Binding{ID: bson.NewObjectID(), TaskID: task, TaskKey: "DEMO-1"}
		require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", At: now, Bind: &b}))
		require.NoError(t, store.BindInterval(ctx, "s1", b, now))
	}
	bound := func() (bool, bool) {
		s, err := store.FindSession(ctx, "s1")
		require.NoError(t, err)
		intervals, err := store.IntervalsForSession(ctx, "s1")
		require.NoError(t, err)
		open := false
		for i := range intervals {
			open = open || intervals[i].TaskID == task && intervals[i].To == nil
		}
		return s.TaskID != nil && *s.TaskID == task, open
	}
	seen := func() (*model.Session, *model.Interval) {
		s, err := store.FindSession(ctx, "s1")
		require.NoError(t, err)
		intervals, err := store.IntervalsForSession(ctx, "s1")
		require.NoError(t, err)
		for i := range intervals {
			if intervals[i].To == nil {
				return s, &intervals[i]
			}
		}
		t.Fatal("no open interval")
		return nil, nil
	}

	bind()
	session, interval := seen()
	bind() // claimed again since it was read
	require.NoError(t, store.EndBinding(ctx, session, task))
	require.NoError(t, store.EndInterval(ctx, interval, now))
	row, open := bound()
	assert.True(t, row, "the binding of the new claim")
	assert.True(t, open, "its interval")

	session, interval = seen()
	require.NoError(t, store.EndBinding(ctx, session, task))
	require.NoError(t, store.EndInterval(ctx, interval, now))
	row, open = bound()
	assert.False(t, row || open)
}

// Of the first hooks of a session that arrive at the same moment, one opens it. A
// session that its channel told of first is still opened by its first hook.
func TestMarkOpened_Once(t *testing.T) {
	store := storage.NewMongoStorage(dockermongo.PackageDatabase(t))
	ctx := tenant.Set(t.Context(), "tenant-"+bson.NewObjectID().Hex())
	require.NoError(t, store.EnsureIndexes(ctx))
	now := utc.Now()
	require.NoError(t, store.TouchChannel(ctx, "many", now))
	project := bson.NewObjectID()
	var wg sync.WaitGroup
	var first atomic.Int32
	for range 8 {
		wg.Go(func() {
			ok, err := store.MarkOpened(ctx, "many", project, now)
			if assert.NoError(t, err) && ok {
				first.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, first.Load())
}

// A binding from before each claim had an id of its own is ended all the same.
func TestEndBinding_OfABindingWithoutAnID(t *testing.T) {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	store := storage.NewMongoStorage(ses)
	ctx := tenant.Set(t.Context(), owner)
	require.NoError(t, store.EnsureIndexes(ctx))
	now, task := utc.Now().Truncate(time.Millisecond), bson.NewObjectID()
	_, err := ses.Collection("agent_sessions").InsertOne(ctx, bson.M{"tenantID": owner, "sessionID": "s1", "taskID": task, "lastEventAt": now})
	require.NoError(t, err)
	_, err = ses.Collection("agent_session_tasks").InsertOne(ctx, bson.M{"tenantID": owner, "sessionID": "s1", "taskID": task, "from": now.Add(-time.Hour)})
	require.NoError(t, err)

	s, err := store.FindSession(ctx, "s1")
	require.NoError(t, err)
	require.NoError(t, store.EndBinding(ctx, s, task))
	intervals, err := store.IntervalsForSession(ctx, "s1")
	require.NoError(t, err)
	require.Len(t, intervals, 1)
	require.NoError(t, store.EndInterval(ctx, &intervals[0], now))

	s, err = store.FindSession(ctx, "s1")
	require.NoError(t, err)
	assert.Nil(t, s.TaskID)
	intervals, err = store.IntervalsForSession(ctx, "s1")
	require.NoError(t, err)
	assert.NotNil(t, intervals[0].To)
}
