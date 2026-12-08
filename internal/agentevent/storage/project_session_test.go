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

// HERO-80: the project lists the sessions its rules caught. Events of a
// token that may not see the project never show up.
func TestProjectSessions_List(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentsessions")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HOME", Area: "Home"}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HOME-7", ProjectID: proj.ID}
	owner := tenant.Set(context.Background(), "u1")
	work := areascope.With(owner, &areascope.Scope{Areas: []string{"Work"}})
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Routes: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	routes, err := service.NewRouteService(service.RouteConfig{
		Storage: store, Sessions: store, Projects: oneProject{proj}, Tasks: oneTask{task}, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	_, _, err = routes.AddRoute(owner, proj.ID.Hex(), model.RouteCwdPrefix, "/Users/me/code/home")
	require.NoError(t, err)

	send := func(ctx context.Context, sid string) {
		t.Helper()
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Machine: "mac", Payload: map[string]any{
			"session_id": sid, "hook_event_name": "PostToolUse", "tool_name": "Bash", "cwd": "/Users/me/code/home",
			"_iamhero": map[string]any{"git_branch": "main"},
		}})
		require.NoError(t, ingestErr)
	}
	send(owner, "sess-a")
	send(owner, "sess-a")
	send(owner, "sess-b")
	send(work, "sess-w") // routed nowhere: Work token, Home project

	list, err := routes.ListProjectSessions(owner, proj.ID.Hex())
	require.NoError(t, err)
	require.Len(t, list, 2, "the Work-token session is not listed")
	byID := map[string]model.ProjectSession{}
	for _, s := range list {
		byID[s.SessionID] = s
	}
	assert.Equal(t, 2, byID["sess-a"].Events)
	assert.Equal(t, "main", byID["sess-a"].Branch)
	assert.Equal(t, "mac", byID["sess-a"].Machine)
}
