//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// HERO-29 done criterion: an event from a Work-limited token never attaches
// to a Home project — neither on arrival nor in a later back-fill, which
// runs in the owner's (unlimited) request.
func TestRoutes_ScopedTokenEventsStayInTheirAreas(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentroutes_scope")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	home := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HOME", Area: "Home"}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HOME-1"}
	owner := tenant.Set(context.Background(), "u1")
	work := areascope.With(owner, &areascope.Scope{Areas: []string{"Work"}})
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Routes: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	routes, err := service.NewRouteService(service.RouteConfig{
		Storage: store, Sessions: store, Projects: oneProject{home}, Tasks: oneTask{task}, Logger: zap.NewNop(),
	})
	require.NoError(t, err)

	send := func(ctx context.Context, sid string) {
		t.Helper()
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Machine: "laptop", Payload: map[string]any{
			"session_id": sid, "hook_event_name": "UserPromptSubmit", "cwd": "/Users/me/code/home-app",
			"_iamhero": map[string]any{"git_branch": "feature/HOME-1-x"},
		}})
		require.NoError(t, ingestErr)
	}
	events := ses.Collection("agent_events")
	count := func(filter bson.D) int64 {
		n, countErr := events.CountDocuments(context.Background(), filter)
		require.NoError(t, countErr)
		return n
	}

	// Before the rule: one event from the Work token, one from the owner.
	send(work, "w1")
	send(owner, "o1")
	_, linked, err := routes.AddRoute(owner, home.ID.Hex(), model.RouteCwdPrefix, "/Users/me/code/home-app")
	require.NoError(t, err)
	assert.Equal(t, 1, linked, "the back-fill takes the owner's event only")

	// After the rule: the same split on arrival.
	send(work, "w2")
	send(owner, "o2")

	assert.EqualValues(t, 2, count(bson.D{{Key: "projectKey", Value: "HOME"}}))
	assert.Zero(t, count(bson.D{{Key: "scoped", Value: true}, {Key: "projectID", Value: bson.D{{Key: "$exists", Value: true}}}}),
		"no Work-token event is in the Home project")
	assert.Zero(t, count(bson.D{{Key: "scoped", Value: true}, {Key: "taskID", Value: bson.D{{Key: "$exists", Value: true}}}}),
		"nor linked to its task through the branch name")
	assert.EqualValues(t, 2, count(bson.D{{Key: "scoped", Value: true}, {Key: "scopeAreas", Value: "Work"}}),
		"the event keeps the token's areas for later back-fills")
}
