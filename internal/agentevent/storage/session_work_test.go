//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestWorkedBetweenAndSessionOfActor(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_session_work")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	s, ctx := storage.NewMongoStorage(ses), tenant.Set(t.Context(), "alice")
	noon := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

	minute := func(n int) time.Time { return noon.Add(time.Duration(n) * time.Minute) }
	for i, event := range []string{"UserPromptSubmit", model.HookPostToolUse, model.HookStop, model.HookNotification, model.HookSessionEnd} {
		require.NoError(t, s.InsertEvent(ctx, &model.Event{TenantID: "alice", SessionID: "s1", HookEvent: event, ReceivedAt: minute(i)}))
	}
	for name, tc := range map[string]struct {
		session  string
		from, to int // minutes after noon
		want     bool
	}{
		"a prompt":                      {"s1", -1, 0, true},
		"a tool call":                   {"s1", 0, 1, true},
		"stop, a notification, the end": {"s1", 1, 9, false},
		"work of another session":       {"s2", -1, 9, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, werr := s.WorkedBetween(ctx, tc.session, minute(tc.from), minute(tc.to))
			require.NoError(t, werr)
			assert.Equal(t, tc.want, got)
		})
	}

	_, err = ses.Collection("agent_sessions").InsertMany(ctx, []any{
		bson.M{"tenantID": "alice", "sessionID": "claude-1", "mcpCallers": bson.A{"tok#abc"}, "closed": true, "createdAt": noon, "lastEventAt": noon},
		bson.M{"tenantID": "alice", "sessionID": "codex-1", "createdAt": noon, "lastEventAt": noon},
		bson.M{"tenantID": "bob", "sessionID": "claude-2", "mcpCallers": bson.A{"tok#other"}, "createdAt": noon, "lastEventAt": noon},
	})
	require.NoError(t, err)
	for actor, want := range map[string]string{"tok#abc": "claude-1", "tok#codex-1": "codex-1", "tok#other": "", "tok": ""} {
		got, aerr := s.SessionOfActor(ctx, actor, noon.Add(time.Hour))
		require.NoError(t, aerr)
		assert.Equal(t, want, got, actor)
	}
	got, err := s.SessionOfActor(ctx, "tok#abc", noon.Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, got, "it did not exist then")

	_, err = ses.Collection("agent_sessions").InsertMany(ctx, []any{
		bson.M{"tenantID": "alice", "sessionID": "p-1", "mcpCallers": bson.A{"tok#proc"}, "createdAt": minute(0), "lastEventAt": minute(9)},
		bson.M{"tenantID": "alice", "sessionID": "p-2", "mcpCallers": bson.A{"tok#proc"}, "createdAt": minute(10), "lastEventAt": minute(19)},
		bson.M{"tenantID": "alice", "sessionID": "p-3", "mcpCallers": bson.A{"tok#proc"}, "createdAt": minute(20), "lastEventAt": minute(40)},
		bson.M{"tenantID": "bob", "sessionID": "p-4", "mcpCallers": bson.A{"tok#proc"}, "createdAt": minute(10), "lastEventAt": minute(19)},
	})
	require.NoError(t, err)
	for _, tc := range []struct {
		from, to int
		want     []string
	}{
		{5, 25, []string{"p-1", "p-2", "p-3"}},
		{9, 10, []string{"p-1", "p-2"}},
		{19, 19, []string{"p-2"}},
		{41, 50, []string{}},
	} {
		ids, lerr := s.SessionsOfActor(ctx, "tok#proc", minute(tc.from), minute(tc.to))
		require.NoError(t, lerr)
		assert.Equal(t, tc.want, ids, "%d..%d", tc.from, tc.to)
	}
}
