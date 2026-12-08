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
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// HERO-90 done criterion: a project with two repos; an event from either
// routes to it; a repo is removed by any URL form of its remote.
func TestRepos_TwoReposRouteToOneProject(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentrepos")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "SHOP"}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "SHOP-1"}
	ctx := tenant.Set(context.Background(), "u1")
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Routes: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	routes, err := service.NewRouteService(service.RouteConfig{
		Storage: store, Sessions: store, Projects: oneProject{proj}, Tasks: oneTask{task}, Logger: zap.NewNop(),
	})
	require.NoError(t, err)

	_, _, err = routes.AddRepo(ctx, proj.ID.Hex(), "git@github.com:acme/shop-api.git", "backend")
	require.NoError(t, err)
	_, _, err = routes.AddRepo(ctx, proj.ID.Hex(), "https://github.com/acme/shop-web", "frontend")
	require.NoError(t, err)
	_, _, err = routes.AddRepo(ctx, proj.ID.Hex(), "github.com/acme/x", "a label that is much longer than forty characters")
	require.Error(t, err)

	for _, remote := range []string{"https://github.com/acme/shop-api", "git@github.com:acme/shop-web.git"} {
		_, err = svc.Ingest(ctx, &agentevent.IngestInput{Machine: "mac", Payload: map[string]any{
			"session_id": remote, "hook_event_name": "UserPromptSubmit", "cwd": "/w",
			"_iamhero": map[string]any{"git_remote": remote, "git_branch": "main"},
		}})
		require.NoError(t, err)
	}
	list, err := routes.ListRoutes(ctx, proj.ID.Hex())
	require.NoError(t, err)
	require.Len(t, list.Routes, 2)
	assert.EqualValues(t, 2, list.Events, "events from both repos")
	labels := []string{list.Routes[0].Label, list.Routes[1].Label}
	assert.ElementsMatch(t, []string{"backend", "frontend"}, labels)

	require.NoError(t, routes.RemoveRepo(ctx, proj.ID.Hex(), "https://github.com/acme/shop-api.git"))
	assert.ErrorIs(t, routes.RemoveRepo(ctx, proj.ID.Hex(), "github.com/acme/shop-api"), agentevent.ErrRouteNotFound)
	list, err = routes.ListRoutes(ctx, proj.ID.Hex())
	require.NoError(t, err)
	assert.Len(t, list.Routes, 1)
}
