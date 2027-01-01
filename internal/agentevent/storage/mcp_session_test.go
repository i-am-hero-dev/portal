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

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// What the hook reports about the session's MCP calls is stored, kept by an
// event without it, and added to when the session goes on in a new process.
func TestSession_KnownByItsMCPCalls(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_mcp_session")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{&taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}}, Routes: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	token := "tok"
	hook := func(iamhero map[string]any) {
		_, ingestErr := svc.Ingest(actor.Set(ctx, actor.Actor{ID: token, Type: actor.TypeAgent}), &agentevent.IngestInput{Machine: "laptop", Payload: map[string]any{
			"session_id": "s1", "hook_event_name": "UserPromptSubmit", "cwd": "/work/demo", "_iamhero": iamhero,
		}})
		require.NoError(t, ingestErr)
	}
	madeBy := func(caller string) bool {
		s, findErr := store.FindSession(ctx, "s1")
		require.NoError(t, findErr)
		return s.MadeBy(caller)
	}
	hook(map[string]any{"mcp_session": "7-100-5"})
	assert.True(t, madeBy("tok#7-100-5"))
	hook(map[string]any{})
	assert.True(t, madeBy("tok#7-100-5"), "an event without it keeps it")
	hook(map[string]any{"mcp_session": "7-200-5"})
	assert.True(t, madeBy("tok#7-200-5"))
	assert.True(t, madeBy("tok#7-100-5"), "the first process may still run")
	assert.False(t, madeBy("tok#7-300-5"))
	hook(map[string]any{"mcp_session": "7-300"})
	assert.False(t, madeBy("tok#7-300"), "a pid without its start: an older plugin")

	token = "stranger"
	hook(map[string]any{"mcp_session": "7-900-5"})
	assert.False(t, madeBy("stranger#7-900-5"), "another token cannot make the session its own")
	assert.True(t, madeBy("tok#7-200-5"), "and takes nothing from it")
	token = "tok"
	// Two first events at once: both read the session before either wrote it.
	for _, first := range []string{"tok", "stranger"} {
		require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "race", TokenID: first, MCPCaller: first + "#7-800-5", At: utc.Now()}))
	}
	race, err := store.FindSession(ctx, "race")
	require.NoError(t, err)
	assert.Equal(t, "tok", race.TokenID)
	assert.Equal(t, []string{"tok#7-800-5"}, race.MCPCallers, "only one token gets the session")

	found := func(c context.Context, name string) string {
		s, findErr := store.FindMCPSession(c, name)
		if findErr != nil {
			require.ErrorIs(t, findErr, agentevent.ErrSessionNotFound)
			return ""
		}
		return s.SessionID
	}
	assert.Equal(t, "s1", found(ctx, "tok#7-200-5"))
	assert.Empty(t, found(ctx, "tok#7-300-5"))
	assert.Empty(t, found(tenant.Set(context.Background(), "u2"), "7-200"), "another tenant")
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s2", TokenID: "tok", MCPCaller: "tok#7-200-5", At: utc.Now().Add(time.Minute)}))
	assert.Equal(t, "s2", found(ctx, "tok#7-200-5"), "the same process after /clear: the newest one")
	ended := utc.Now().Add(2 * time.Minute)
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", At: ended, EndedAt: &ended, Closed: true}))
	assert.Equal(t, "s2", found(ctx, "tok#7-200-5"), "the end of the old one is reported late")
}
