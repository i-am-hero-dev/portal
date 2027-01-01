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
	"iamhero.dev/pkg/tenant"
)

// HERO-271 on a real MongoDB: a proposed repo is stored pending and links no
// events, GitHub delivery (RoutesByRemote) and hook routing ignore it, the
// owner's confirm turns it into a normal repo (with a back-fill), reject
// deletes it, and a repo stored without status (older data) counts as confirmed.
func TestRepos_PendingProposalLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentrepos_pending")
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
	pid := proj.ID.Hex()
	told := 0 // how many times the open pages heard of a change
	routes.OnRulesChange(func(_ context.Context, id bson.ObjectID) {
		assert.Equal(t, proj.ID, id)
		told++
	})

	send := func(sid string) {
		t.Helper()
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Machine: "mac", Payload: map[string]any{
			"session_id": sid, "hook_event_name": "UserPromptSubmit", "cwd": "/w",
			"_iamhero": map[string]any{"git_remote": "git@github.com:acme/api.git", "git_branch": "main"},
		}})
		require.NoError(t, ingestErr)
	}
	linked := func() int64 {
		n, countErr := ses.Collection("agent_events").CountDocuments(context.Background(), bson.D{{Key: "projectKey", Value: "SHOP"}})
		require.NoError(t, countErr)
		return n
	}

	send("before") // an unlinked event the back-fill could catch
	r, err := routes.ProposeRepo(ctx, pid, "https://github.com/acme/api", "backend", "MCP · Claude Code")
	require.NoError(t, err)
	assert.True(t, r.IsPending())
	assert.Equal(t, 1, told, "a proposal shows by itself")
	assert.Equal(t, "MCP · Claude Code", r.ProposedBy)
	assert.False(t, r.ProposedAt.IsZero())
	assert.EqualValues(t, 0, linked(), "a pending repo back-fills nothing")

	send("after")
	assert.EqualValues(t, 0, linked(), "a pending repo routes no new event")
	byRemote, err := store.RoutesByRemote(ctx, "github.com/acme/api")
	require.NoError(t, err)
	assert.Empty(t, byRemote, "GitHub delivery ignores a pending repo")
	list, err := routes.ListRoutes(ctx, pid)
	require.NoError(t, err)
	require.Len(t, list.Routes, 1, "the panel and list_project_repos still show it")

	_, _, err = routes.ConfirmRepo(ctx, pid, bson.NewObjectID().Hex())
	assert.ErrorIs(t, err, agentevent.ErrRouteNotFound)

	_, n, err := routes.ConfirmRepo(ctx, pid, r.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, 2, n, "confirming back-fills like a repo the owner added")
	assert.EqualValues(t, 2, linked())
	byRemote, err = store.RoutesByRemote(ctx, "github.com/acme/api")
	require.NoError(t, err)
	assert.Len(t, byRemote, 1)
	_, _, err = routes.ConfirmRepo(ctx, pid, r.ID.Hex())
	assert.ErrorIs(t, err, agentevent.ErrRouteNotFound, "a confirmed repo cannot be confirmed again")
	assert.ErrorIs(t, routes.RejectRepo(ctx, pid, r.ID.Hex()), agentevent.ErrRouteNotFound, "reject only deletes pending repos")

	// reject deletes a pending repo; remove_repo removes a pending one too
	r2, err := routes.ProposeRepo(ctx, pid, "github.com/acme/web", "", "claude")
	require.NoError(t, err)
	require.NoError(t, routes.RejectRepo(ctx, pid, r2.ID.Hex()))
	_, err = routes.ProposeRepo(ctx, pid, "github.com/acme/infra", "", "claude")
	require.NoError(t, err)
	require.NoError(t, routes.RemoveRepo(ctx, pid, "git@github.com:acme/infra.git"))
	list, err = routes.ListRoutes(ctx, pid)
	require.NoError(t, err)
	require.Len(t, list.Routes, 1)
	assert.False(t, list.Routes[0].IsPending())
	assert.Equal(t, 6, told, "confirm, two more proposals, a reject and a removal; a refused call tells nothing")

	// older data: no status field at all is confirmed
	_, err = ses.Collection("agent_routes").InsertOne(context.Background(), bson.D{
		{Key: "tenantID", Value: "u1"},
		{Key: "projectID", Value: proj.ID},
		{Key: "projectKey", Value: "SHOP"},
		{Key: "kind", Value: model.RouteGitRemote},
		{Key: "pattern", Value: "github.com/acme/old"},
	})
	require.NoError(t, err)
	byRemote, err = store.RoutesByRemote(ctx, "github.com/acme/old")
	require.NoError(t, err)
	assert.Len(t, byRemote, 1)
}
