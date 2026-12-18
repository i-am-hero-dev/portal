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
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

type oneTask struct{ t *taskmodel.Task }

func (o oneTask) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	if key != o.t.Key {
		return nil, errx.NotFound("task not found")
	}
	return o.t, nil
}

func hook(event, tool, key string) map[string]any {
	p := map[string]any{
		"session_id": "s1", "hook_event_name": event, "tool_name": tool,
		"tool_input": map[string]any{"task_key": key, "$weird.key": 1},
	}
	return p
}

func TestMongoStorage_ClaimLinksEventsReleaseUnlinks(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentevents")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "idempotent")

	// TTL index exists with expireAfterSeconds 0.
	cur, err := ses.Collection("agent_events").Indexes().List(context.Background())
	require.NoError(t, err)
	var idx []bson.M
	require.NoError(t, cur.All(context.Background(), &idx))
	ttl := false
	for _, i := range idx {
		if i["name"] == "expireAt_1" {
			ttl = true
			assert.EqualValues(t, 0, i["expireAfterSeconds"])
		}
	}
	require.True(t, ttl, "TTL index on expireAt")

	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-30"}
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	send := func(event, tool, key string) {
		t.Helper()
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Payload: hook(event, tool, key), Machine: "mac"})
		require.NoError(t, ingestErr)
	}
	events := ses.Collection("agent_events")
	count := func(filter bson.D) int64 {
		n, countErr := events.CountDocuments(context.Background(), filter)
		require.NoError(t, countErr)
		return n
	}

	send("SessionStart", "", "")
	assert.EqualValues(t, 1, count(bson.D{{Key: "expireAt", Value: bson.D{{Key: "$exists", Value: true}}}, {Key: "taskID", Value: bson.D{{Key: "$exists", Value: false}}}}), "raw event has expireAt")

	send("PostToolUse", model.ToolClaimTask, "HERO-30")
	send("PostToolUse", "Bash", "")
	linked := bson.D{{Key: "taskID", Value: task.ID}, {Key: "expireAt", Value: bson.D{{Key: "$exists", Value: false}}}}
	assert.EqualValues(t, 2, count(linked), "claim and the following event are linked, no expireAt")

	sess, err := store.FindSession(ctx, "s1")
	require.NoError(t, err)
	assert.Equal(t, "HERO-30", sess.TaskKey)
	assert.Equal(t, "Bash", sess.LastTool)
	assert.Equal(t, "mac", sess.Machine)

	send("PostToolUse", model.ToolReleaseTask, "HERO-30")
	send("PostToolUse", "Bash", "")
	assert.EqualValues(t, 3, count(linked), "release event linked, the one after is not")
	sess, err = store.FindSession(ctx, "s1")
	require.NoError(t, err)
	assert.Nil(t, sess.TaskID)

	// Tenant isolation: another tenant does not see the session.
	_, err = store.FindSession(tenant.Set(context.Background(), "u2"), "s1")
	assert.ErrorIs(t, err, agentevent.ErrSessionNotFound)
}

// LivenessFor over real Mongo: 2 tasks, 3 sessions, a second tenant, a
// released session and a task nobody ever worked on.
func TestMongoStorage_LivenessFor(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentliveness")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{&taskmodel.Task{}}, Logger: zap.NewNop(), Clock: func() time.Time { return now }})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")

	t1, t2, never := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	bind := func(c context.Context, sid string, task bson.ObjectID, age time.Duration, tool string) {
		t.Helper()
		require.NoError(t, store.ApplySession(c, &model.SessionUpdate{
			SessionID: sid, Machine: "mac", LastTool: tool, At: now.Add(-age),
			Bind: &model.Binding{TaskID: task, TaskKey: "HERO-1"},
		}))
	}
	bind(ctx, "a", t1, 3*time.Minute, "Bash")
	bind(ctx, "b", t1, 3*time.Hour, "Read")
	bind(ctx, "c", t2, 30*time.Minute, "Edit")
	bind(ctx, "released", never, time.Minute, "Bash")
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "released", At: now, Unbind: true}))
	bind(tenant.Set(context.Background(), "u2"), "other", t1, time.Minute, "Bash")

	got, err := svc.LivenessFor(ctx, []bson.ObjectID{t1, t2, never})
	require.NoError(t, err)
	require.Len(t, got, 2, "the never-worked task and the released session are absent")
	assert.Equal(t, model.LivenessActive, got[t1].State)
	assert.Equal(t, 2, got[t1].Sessions, "another tenant's session is not counted")
	assert.Equal(t, "Bash", got[t1].LastTool)
	assert.Equal(t, model.LivenessPaused, got[t2].State)
	assert.Equal(t, 1, got[t2].Sessions)
}

// FeedFor over real Mongo: summaries come from the projected fields, the
// last prompt is found, and tool_response never leaves the database.
func TestMongoStorage_FeedFor(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentfeed")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-32"}
	svc, err := service.New(service.Config{Storage: store, Tasks: oneTask{task}, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	send := func(p map[string]any) {
		t.Helper()
		p["session_id"], p["cwd"] = "s1", "/repo"
		_, ingestErr := svc.Ingest(ctx, &agentevent.IngestInput{Payload: p, Machine: "mac"})
		require.NoError(t, ingestErr)
	}
	send(map[string]any{"hook_event_name": "PostToolUse", "tool_name": model.ToolClaimTask, "tool_input": map[string]any{"task_key": "HERO-32"}})
	send(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "do the thing\nplease"})
	send(map[string]any{
		"hook_event_name": "PostToolUse", "tool_name": "Bash",
		"tool_input":    map[string]any{"command": "<img src=x onerror=alert(1)>"},
		"tool_response": map[string]any{"stdout": "SECRET-OUTPUT"},
	})
	send(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/a/b.go"}})

	feed, err := svc.FeedFor(ctx, task.ID)
	require.NoError(t, err)
	require.Len(t, feed.Recent, 4, "claim, prompt, bash, edit")
	assert.Equal(t, "Edit", feed.Recent[0].Tool, "newest first")
	assert.Equal(t, "a/b.go", feed.Recent[0].Summary, "relative to cwd")
	assert.Equal(t, "<img src=x onerror=alert(1)>", feed.Recent[1].Summary, "kept verbatim; the view escapes it")
	assert.Equal(t, "claim_task", feed.Recent[3].Tool)
	require.NotNil(t, feed.Prompt)
	assert.Equal(t, "do the thing", feed.Prompt.Summary)
	assert.Len(t, feed.Beats, 4)

	raw, err := store.RecentEvents(ctx, task.ID, "", 10)
	require.NoError(t, err)
	for _, e := range raw {
		assert.NotContains(t, e.Payload, "tool_response", "projection leaves the output in the database")
	}

	other, err := svc.FeedFor(tenant.Set(context.Background(), "u2"), task.ID)
	require.NoError(t, err)
	assert.Empty(t, other.Recent, "tenant isolation")
}
