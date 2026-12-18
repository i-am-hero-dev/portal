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

// A directory proposed through an API token (MCP add_directory) is pending
// like a proposed repo: it neither back-fills nor routes new events until the
// owner confirms it on the project page, and confirming back-fills.
func TestDirectories_PendingProposalLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentdirs_pending")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "NOTES"}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "NOTES-1"}
	ctx := tenant.Set(context.Background(), "u1")
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Routes: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	routes, err := service.NewRouteService(service.RouteConfig{
		Storage: store, Sessions: store, Projects: oneProject{proj}, Tasks: oneTask{task}, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	pid := proj.ID.Hex()

	send := func(sid string) {
		t.Helper()
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Machine: "laptop", Payload: map[string]any{
			"session_id": sid, "hook_event_name": "UserPromptSubmit", "cwd": "/Users/me/docs/runbooks",
		}})
		require.NoError(t, ingestErr)
	}
	linked := func() int64 {
		n, countErr := ses.Collection("agent_events").CountDocuments(context.Background(), bson.D{{Key: "projectKey", Value: "NOTES"}})
		require.NoError(t, countErr)
		return n
	}

	_, err = routes.ProposeDirectory(ctx, pid, "docs", "claude")
	require.Error(t, err, "a relative path is refused")

	send("before")
	r, err := routes.ProposeDirectory(ctx, pid, "/Users/me/docs/", "MCP · Claude Code")
	require.NoError(t, err)
	assert.True(t, r.IsPending())
	assert.Equal(t, "/Users/me/docs", r.Pattern)
	assert.EqualValues(t, 0, linked(), "a pending directory back-fills nothing")
	send("after")
	assert.EqualValues(t, 0, linked(), "a pending directory routes no new event")

	_, n, err := routes.ConfirmRepo(ctx, pid, r.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, 2, n, "confirming back-fills like a directory the owner added")
	send("confirmed")
	assert.EqualValues(t, 3, linked())

	require.NoError(t, routes.RemoveDirectory(ctx, pid, "/Users/me/docs/"))
	assert.ErrorIs(t, routes.RemoveDirectory(ctx, pid, "/Users/me/docs"), agentevent.ErrRouteNotFound)
}
