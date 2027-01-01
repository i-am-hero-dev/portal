//go:build integration

package storage_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/handlers"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestLeaseCommandBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	ctx := tenant.Set(context.Background(), "alice")
	ses := dockermongo.SharedSession(t, "lease_budget")
	sessions := eventstore.NewMongoStorage(ses)
	require.NoError(t, sessions.EnsureIndexes(ctx))
	messages := storage.New(ses)
	require.NoError(t, messages.EnsureIndexes(ctx))
	svc, err := service.New(service.Config{Storage: messages, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(), Sessions: sessions})
	require.NoError(t, err)
	pid := bson.NewObjectID()
	var stats atomic.Pointer[mg.OpStats]
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		measured, counter := mg.WithOpStats(actor.Set(ctx, actor.Actor{ID: "token", Type: actor.TypeAgent}))
		stats.Store(counter)
		c.SetContext(areascope.With(measured, &areascope.Scope{ProjectIDs: []bson.ObjectID{pid}}))
		return c.Next()
	})
	handlers.New(sessions, svc).WithRunner(svc).RegisterRoutes(app)
	now := utc.Now()
	lease := func(ids []string) []handlers.LeasedMessage {
		t.Helper()
		raw, marshalErr := json.Marshal(handlers.LeaseRequest{RunnerID: "runner", SessionIDs: ids})
		require.NoError(t, marshalErr)
		code, body := postJSON(t, app, "/api/v1/agent-messages/lease", string(raw))
		require.Equal(t, 200, code, body)
		var out handlers.LeaseResponse
		require.NoError(t, json.Unmarshal([]byte(body), &out))
		st := stats.Load()
		t.Logf("%d sessions, %d leased: %d commands in %s", len(ids), len(out.Messages), st.Ops(), st.Time())
		return out.Messages
	}
	register := func(id string, task bson.ObjectID) {
		t.Helper()
		_, insertErr := ses.Collection("agent_sessions").InsertOne(ctx, bson.M{"tenantID": "alice", "sessionID": id, "taskID": task})
		require.NoError(t, insertErr)
	}
	for _, n := range []int{1, 50} {
		id := fmt.Sprintf("session-%d", n)
		task := bson.NewObjectID()
		register(id, task)
		_, err = ses.Collection("tasks").InsertOne(ctx, bson.M{"_id": task, "tenantID": "alice", "projectID": pid})
		require.NoError(t, err)
		wantIDs := make([]string, n)
		for i := range n {
			oid := bson.NewObjectID()
			wantIDs[i] = oid.Hex()
			require.NoError(t, messages.Insert(ctx, &agentmsg.Message{ID: oid, TenantID: "alice", SessionID: id, Kind: agentmsg.KindDirect, Text: "delivery", CreatedAt: now.Add(time.Duration(i-n) * time.Second), ExpireAt: now.Add(time.Hour)}))
		}
		got := lease([]string{id})
		require.Len(t, got, min(n, 20))
		for i := range got {
			require.Equal(t, wantIDs[i], got[i].ID)
		}
		require.EqualValues(t, 6, stats.Load().Ops())
	}
	// A shared task goes to the first eligible session. A hidden task
	// contributes nothing, even when a session is bound to it.
	task, hidden := bson.NewObjectID(), bson.NewObjectID()
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{bson.M{"_id": task, "tenantID": "alice", "projectID": pid}, bson.M{"_id": hidden, "tenantID": "alice", "projectID": bson.NewObjectID()}})
	require.NoError(t, err)
	for _, id := range []bson.ObjectID{task, hidden} {
		require.NoError(t, messages.Insert(ctx, &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "alice", TaskID: id, Text: "comment", CreatedAt: now, ExpireAt: now.Add(time.Hour)}))
	}
	ids := make([]string, 0, 50)
	ids = append(ids, "unknown", "hidden")
	register("hidden", hidden)
	for i := range 48 {
		id := fmt.Sprintf("shared-%d", i)
		register(id, task)
		ids = append(ids, id)
	}
	got := lease(ids)
	require.Len(t, got, 1)
	require.Equal(t, "shared-0", got[0].SessionID)
	require.EqualValues(t, 6, stats.Load().Ops())
	require.Empty(t, lease(ids))
	require.EqualValues(t, 4, stats.Load().Ops())
	count, err := ses.Collection("agent_sessions").CountDocuments(ctx, bson.M{"channelSeenAt": bson.M{"$exists": true}})
	require.NoError(t, err)
	require.EqualValues(t, 51, count)
}

func postJSON(t *testing.T, app *fiber.App, path, body string) (code int, respBody string) {
	t.Helper()
	req := httptest.NewRequest(fiber.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}
