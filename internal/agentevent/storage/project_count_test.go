//go:build integration

package storage_test

import (
	"context"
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

// The number of events on the project page is the number stored: an event that
// was refused is not counted, and a count that was refused is made up for.
func TestInsertEvent_ProjectCountFollowsTheEvents(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_project_event_count")
	ctx := tenant.Set(context.Background(), "alice")
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	project, start := bson.NewObjectID(), utc.Now().Add(-time.Hour)
	event := func(minute int, hook string) *model.Event {
		return &model.Event{ID: bson.NewObjectID(), SessionID: "s1", HookEvent: hook, ProjectID: &project,
			ReceivedAt: start.Add(time.Duration(minute) * time.Minute), Payload: bson.M{}}
	}
	events := func() int {
		t.Helper()
		list, err := store.ProjectSessions(ctx, project, start.Add(-time.Hour), 10)
		require.NoError(t, err)
		require.Len(t, list, 1)
		return list[0].Events
	}
	rows := ses.Collection("agent_project_sessions")
	refuse := func(validator bson.M) {
		t.Helper()
		require.NoError(t, rows.Database().RunCommand(ctx, bson.D{{Key: "collMod", Value: rows.Name()}, {Key: "validator", Value: validator}}).Err())
	}

	first := event(0, "PostToolUse")
	require.NoError(t, store.InsertEvent(ctx, first))
	require.Error(t, store.InsertEvent(ctx, first), "the same id again")
	assert.Equal(t, 1, events(), "an event that is not stored is not counted")

	refuse(bson.M{"events": bson.M{"$lt": 2}})
	require.Error(t, store.InsertEvent(ctx, event(1, "PostToolUse")), "neither the count nor the recount can be written")
	assert.Equal(t, 1, events())
	refuse(bson.M{})
	require.NoError(t, store.InsertEvent(ctx, event(2, "PostToolUse")))
	assert.Equal(t, 2, events(), "one short after the outage")
	end := event(3, model.HookSessionEnd)
	end.ProjectID = nil // the session held a task to the end
	require.NoError(t, store.InsertEvent(ctx, end))
	assert.Equal(t, 3, events(), "the end of the session repairs it")

	_, err := rows.UpdateOne(ctx, bson.M{"sessionID": "s1"}, bson.M{"$set": bson.M{"events": 9}})
	require.NoError(t, err)
	require.NoError(t, store.RecountSessions(ctx, project, []string{"s1"}))
	assert.Equal(t, 3, events(), "also a number that is too high")

	// Only the recount works: the count goes wrong on a row of another shape.
	_, err = rows.UpdateOne(ctx, bson.M{"sessionID": "s1"}, bson.M{"$set": bson.M{"events": "three"}})
	require.NoError(t, err)
	require.NoError(t, store.InsertEvent(ctx, event(4, "PostToolUse")))
	assert.Equal(t, 4, events(), "recounted at once")
}
