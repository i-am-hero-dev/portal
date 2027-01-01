//go:build integration

package storage_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Queries of the event, session and route collections read through an
// index and never sort in memory.
func TestIndexPlans(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	const dbName = "test_agentevent_plans"
	ses := container.Session(dbName)
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	db := ses.Collection("x").Database()
	store := storage.NewMongoStorage(ses)
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, store.EnsureIndexes(ctx))

	now := utc.Now()
	for i := range 5 {
		require.NoError(t, store.InsertEvent(ctx, &model.Event{
			TenantID: "u1", SessionID: "s1", HookEvent: "Stop", ReceivedAt: now.Add(time.Duration(i) * time.Second),
		}))
	}
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", Machine: "mac", PluginVersion: "v1", TokenID: "tok", MCPCaller: "tok#7-100-5", At: now}))
	require.NoError(t, store.InsertRoute(ctx, &model.Route{
		TenantID: "u1", ProjectID: bson.NewObjectID(), ProjectKey: "DEMO", Kind: model.RouteGitRemote, Pattern: "github.com/acme/demo",
	}))

	t.Run("plugin version of a machine", func(t *testing.T) {
		ops := mgtest.Profile(t, db, "agent_sessions", func() {
			_, _, err := store.MachinePluginVersion(ctx, "mac", "v1")
			require.NoError(t, err)
		})
		mgtest.RequireIndex(t, ops, "tenantID: 1, machine: 1, lastEventAt: -1")
	})
	t.Run("session of an MCP call", func(t *testing.T) {
		ops := mgtest.Profile(t, db, "agent_sessions", func() {
			_, err := store.FindMCPSession(ctx, "tok#7-100-5")
			require.NoError(t, err)
		})
		mgtest.RequireIndex(t, ops, "tenantID: 1, mcpCallers: 1, lastEventAt: -1")
	})
	t.Run("routes of one repo across tenants", func(t *testing.T) {
		ops := mgtest.Profile(t, db, "agent_routes", func() {
			_, err := store.RoutesByRemote(context.Background(), "github.com/acme/demo")
			require.NoError(t, err)
		})
		mgtest.RequireIndex(t, ops, "kind: 1, pattern: 1")
	})
	t.Run("sessions of a project, whatever its events", func(t *testing.T) {
		project := bson.NewObjectID()
		for i := range 30 {
			require.NoError(t, store.InsertEvent(ctx, &model.Event{
				SessionID: "p" + strconv.Itoa(i%3), HookEvent: "Stop", ProjectID: &project, ReceivedAt: now.Add(time.Duration(i) * time.Second),
			}))
		}
		read := func() {
			list, err := store.ProjectSessions(ctx, project, now.Add(-time.Hour), 2)
			require.NoError(t, err)
			require.Len(t, list, 2)
			require.Equal(t, "p2", list[0].SessionID, "newest first")
			require.Equal(t, 10, list[0].Events)
		}
		require.Empty(t, mgtest.Profile(t, db, "agent_events", read), "the events are not read")
		mgtest.RequireIndex(t, mgtest.Profile(t, db, "agent_project_sessions", read), "tenantID: 1, ownerID: 1, projectID: 1, last: -1")
	})
}
