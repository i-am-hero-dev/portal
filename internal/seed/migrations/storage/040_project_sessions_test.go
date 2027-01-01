//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The rows are summed per person, project and session; an event without an
// owner belongs to the person whose tenant it is, one without a project to
// nobody. A second run changes nothing, and new events add to the rows.
func TestProjectSessions(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_project_sessions_migration")
	ctx := context.Background()
	up := func() {
		t.Helper()
		require.NoError(t, migrations.ProjectSessions(ses, zap.NewNop()).Up(ctx))
	}
	up() // an empty database

	project := bson.NewObjectID()
	at := func(m int) time.Time { return time.Date(2026, 12, 1, 9, m, 0, 0, time.UTC) }
	event := func(session, owner string, m int, more bson.M) bson.M {
		e := bson.M{"tenantID": "alice", "ownerID": owner, "sessionID": session, "projectID": project, "machine": "laptop",
			"receivedAt": at(m), "payload": bson.M{"_iamhero": bson.M{"git_branch": "main"}}}
		for k, v := range more {
			e[k] = v
		}
		return e
	}
	old := event("s1", "", 1, nil)
	delete(old, "ownerID")
	loose := event("s1", "alice", 9, nil)
	delete(loose, "projectID")
	_, err := ses.Collection("agent_events").InsertMany(ctx, []any{
		old, event("s1", "", 2, bson.M{"taskKey": "DEMO-1"}),
		event("s1", "alice", 3, bson.M{"payload": bson.M{"_iamhero": bson.M{"git_branch": "topic"}}}),
		loose, event("s2", "bob", 4, nil),
	})
	require.NoError(t, err)
	up()
	up()

	store := storage.NewMongoStorage(ses)
	alice := tenant.Set(ctx, "alice")
	want := model.ProjectSession{SessionID: "s1", Machine: "laptop", Branch: "topic", First: at(1), Last: at(3), Events: 3, TaskKey: "DEMO-1"}
	list, err := store.ProjectSessions(alice, project, at(0), 10)
	require.NoError(t, err)
	assert.Equal(t, []model.ProjectSession{want}, list)
	bobs, err := store.ProjectSessions(actor.WithOwner(alice, "bob"), project, at(0), 10)
	require.NoError(t, err)
	require.Len(t, bobs, 1)
	assert.Equal(t, "s2", bobs[0].SessionID)

	require.NoError(t, store.InsertEvent(alice, &model.Event{SessionID: "s1", ProjectID: &project, ReceivedAt: at(5), Payload: bson.M{}}))
	want.Last, want.Events = at(5), 4
	list, err = store.ProjectSessions(alice, project, at(0), 10)
	require.NoError(t, err)
	assert.Equal(t, []model.ProjectSession{want}, list, "the new event is added to the same row")

	_, err = ses.Collection("agent_events").DeleteMany(ctx, bson.M{"receivedAt": bson.M{"$ne": at(2)}})
	require.NoError(t, err)
	up()
	list, err = store.ProjectSessions(alice, project, at(0), 10)
	require.NoError(t, err)
	assert.Equal(t, []model.ProjectSession{want}, list, "events that are gone stay counted")
}
