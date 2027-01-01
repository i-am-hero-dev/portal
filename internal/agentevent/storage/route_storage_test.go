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
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type oneProject struct{ p *projectmodel.Project }

func (o oneProject) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != o.p.ID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return o.p, nil
}

// The done criterion of HERO-33: a rule added after the fact attaches the
// events that arrived before it; later events are routed on arrival.
func TestRoutes_AddRuleBackfillsAndRoutesNewEvents(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentroutes")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-33"}
	ctx := tenant.Set(context.Background(), "u1")
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Routes: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	routes, err := service.NewRouteService(service.RouteConfig{
		Storage: store, Sessions: store, Projects: oneProject{proj}, Tasks: oneTask{task}, Logger: zap.NewNop(),
	})
	require.NoError(t, err)

	send := func(sid, cwd, remote, branch string) {
		t.Helper()
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Machine: "mac", Payload: map[string]any{
			"session_id": sid, "hook_event_name": "UserPromptSubmit", "cwd": cwd,
			"_iamhero": map[string]any{"git_remote": remote, "git_branch": branch},
		}})
		require.NoError(t, ingestErr)
	}
	// Yesterday: no rules yet. Three sessions, only two belong to the repo.
	send("a", "/Users/me/code/iamhero.dev", "git@github.com:alice/portal.git", "feature/HERO-33-hooks")
	send("b", "/Users/me/code/iamhero.dev/cmd", "https://github.com/alice/portal", "main")
	send("c", "/Users/me/code/other", "git@github.com:me/other.git", "main")

	events := ses.Collection("agent_events")
	count := func(filter bson.D) int64 {
		n, countErr := events.CountDocuments(context.Background(), filter)
		require.NoError(t, countErr)
		return n
	}
	assert.EqualValues(t, 3, count(bson.D{{Key: "projectID", Value: bson.D{{Key: "$exists", Value: false}}}}))

	_, _, err = routes.AddRoute(ctx, proj.ID.Hex(), "regex", "x")
	require.Error(t, err, "bad kind is a validation error")

	_, linked, err := routes.AddRoute(ctx, proj.ID.Hex(), model.RouteGitRemote, "git@github.com:alice/portal.git")
	require.NoError(t, err)
	assert.Equal(t, 2, linked, "both events of the repo, over ssh and https remotes")
	assert.EqualValues(t, 2, count(bson.D{{Key: "projectKey", Value: "HERO"}}))
	assert.EqualValues(t, 1, count(bson.D{{Key: "taskKey", Value: "HERO-33"}, {Key: "expireAt", Value: bson.D{{Key: "$exists", Value: false}}}}),
		"the branch task links the event and keeps it")
	assert.EqualValues(t, 1, count(bson.D{{Key: "projectKey", Value: "HERO"}, {Key: "expireAt", Value: bson.D{{Key: "$exists", Value: true}}}}),
		"a project-only event still expires")

	listed, err := routes.ListProjectSessions(ctx, proj.ID.Hex())
	require.NoError(t, err)
	byID := map[string]model.ProjectSession{}
	for _, ps := range listed {
		byID[ps.SessionID] = ps
	}
	require.Len(t, byID, 2, "the project page lists the sessions of the linked events")
	assert.Equal(t, "HERO-33", byID["a"].TaskKey)
	assert.Equal(t, "feature/HERO-33-hooks", byID["a"].Branch)
	assert.Equal(t, 1, byID["b"].Events)

	// GitHub App deliveries look rules up by repo, across tenants (HERO-99).
	byRepo, err := store.RoutesByRemote(context.Background(), "github.com/alice/portal")
	require.NoError(t, err)
	require.Len(t, byRepo, 1)
	assert.Equal(t, "u1", byRepo[0].TenantID)

	_, _, err = routes.AddRoute(ctx, proj.ID.Hex(), model.RouteGitRemote, "https://github.com/alice/portal")
	assert.ErrorIs(t, err, agentevent.ErrRouteExists, "same repo through another URL form")

	// Today: a directory rule routes new events as they arrive.
	_, _, err = routes.AddRoute(ctx, proj.ID.Hex(), model.RouteCwdPrefix, "/Users/me/code/other")
	require.NoError(t, err)
	send("c", "/Users/me/code/other/x", "", "main")
	assert.EqualValues(t, 4, count(bson.D{{Key: "projectKey", Value: "HERO"}}), "the old 'other' event was back-filled, the new one routed")

	list, err := routes.ListRoutes(ctx, proj.ID.Hex())
	require.NoError(t, err)
	assert.Len(t, list.Routes, 2)
	assert.EqualValues(t, 4, list.Events)

	// Another tenant sees none of it.
	other, err := routes.ListRoutes(tenant.Set(context.Background(), "u2"), proj.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, other.Routes)
	assert.Zero(t, other.Events)

	require.NoError(t, routes.DeleteRoute(ctx, proj.ID.Hex(), list.Routes[0].ID.Hex()))
	assert.ErrorIs(t, routes.DeleteRoute(ctx, proj.ID.Hex(), list.Routes[0].ID.Hex()), agentevent.ErrRouteNotFound)
}
