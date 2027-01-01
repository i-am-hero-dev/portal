package service_test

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
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// areaTasks resolves keys like the task service does under an area scope: a
// task whose project is outside the scope is "not found".
type areaTasks struct{ tasks map[string]*taskmodel.Task }

func (a areaTasks) GetByKey(ctx context.Context, key string) (*taskmodel.Task, error) {
	t, ok := a.tasks[key]
	if !ok {
		return nil, errx.NotFound("task not found")
	}
	if s := areascope.From(ctx); s != nil {
		allowed := false
		for _, id := range s.ProjectIDs {
			allowed = allowed || id == t.ProjectID
		}
		if !allowed {
			return nil, errx.NotFound("task not found")
		}
	}
	return t, nil
}

func hook(event, tool, key string) map[string]any {
	p := map[string]any{"session_id": "s1", "hook_event_name": event, "cwd": "/repo"}
	if tool != "" {
		p["tool_name"] = tool
	}
	if key != "" {
		p["tool_input"] = map[string]any{"task_key": key}
	}
	return p
}

func newSvc(t *testing.T, store *memStore, tasks ...*taskmodel.Task) *service.Service {
	t.Helper()
	m := map[string]*taskmodel.Task{}
	for _, tk := range tasks {
		m[tk.Key] = tk
	}
	svc, err := service.New(service.Config{Storage: store, Tasks: areaTasks{m}, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc
}

func ingest(ctx context.Context, t *testing.T, svc *service.Service, p map[string]any) *agentevent.IngestResult {
	t.Helper()
	res, err := svc.Ingest(ctx, &agentevent.IngestInput{Payload: p, Machine: "mac"})
	require.NoError(t, err)
	return res
}

func TestService_ClaimBindsFollowingEventsAndReleaseUnbinds(t *testing.T) {
	store := newMemStore()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-30", ProjectID: bson.NewObjectID()}
	svc := newSvc(t, store, task)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("SessionStart", "", ""))
	require.Len(t, store.events, 1)
	assert.Nil(t, store.events[0].TaskID)
	assert.NotNil(t, store.events[0].ExpireAt, "unlinked event expires")
	assert.WithinDuration(t, store.events[0].ReceivedAt.Add(model.RawRetention), *store.events[0].ExpireAt, time.Second)

	res := ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-30"))
	assert.Equal(t, "HERO-30", res.TaskKey)
	assert.Equal(t, task.ID, *store.sessions["s1"].TaskID)

	res = ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	assert.Equal(t, "HERO-30", res.TaskKey)
	last := store.events[len(store.events)-1]
	assert.Equal(t, task.ID, *last.TaskID)
	assert.Nil(t, last.ExpireAt, "linked events are kept forever")
	assert.Equal(t, "Bash", store.sessions["s1"].LastTool)

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolReleaseTask, "HERO-30"))
	assert.Nil(t, store.sessions["s1"].TaskID, "release unbinds")
	assert.NotNil(t, store.events[len(store.events)-1].TaskID, "the release event itself belongs to the task")

	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	after := store.events[len(store.events)-1]
	assert.Nil(t, after.TaskID)
	assert.NotNil(t, after.ExpireAt)
}

// What ends the binding of an old claim must not take the one of a new claim for it.
func TestService_EveryClaimBindsAnew(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"})
	ctx := tenant.Set(context.Background(), "u1")
	claim := hook("PostToolUse", model.ToolClaimTask, "DEMO-1")
	ingest(ctx, t, svc, claim)
	first := store.sessions["s1"].BindID
	require.NotNil(t, first)
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	assert.Equal(t, *first, *store.sessions["s1"].BindID, "work is no claim")
	ingest(ctx, t, svc, claim)
	assert.NotEqual(t, *first, *store.sessions["s1"].BindID)
}

func TestService_StopEndsSessionAndNextEventReopens(t *testing.T) {
	store := newMemStore()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	svc := newSvc(t, store, task)
	ctx := tenant.Set(context.Background(), "u1")

	var ended []string
	svc.OnTurnEnd(func(_ context.Context, id string) { ended = append(ended, id) })
	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	assert.Empty(t, ended)
	ingest(ctx, t, svc, hook("Stop", "", ""))
	assert.Equal(t, []string{"s1"}, ended)
	require.NotNil(t, store.sessions["s1"].EndedAt)
	assert.NotNil(t, store.sessions["s1"].TaskID, "Stop keeps the binding")

	ingest(ctx, t, svc, hook("UserPromptSubmit", "", ""))
	assert.Nil(t, store.sessions["s1"].EndedAt, "a later event reopens the session")

	ingest(ctx, t, svc, hook("SessionEnd", "", ""))
	assert.NotNil(t, store.sessions["s1"].EndedAt)
	assert.Nil(t, store.sessions["s1"].TaskID, "SessionEnd clears the binding")
}

// A background sub-agent that ends after the turn does not reopen it (the
// session would look stuck); one that ends within the turn changes nothing.
func TestService_SubagentStopKeepsEndedTurn(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"})
	ctx := tenant.Set(context.Background(), "u1")
	ingest(ctx, t, svc, hook("UserPromptSubmit", "", ""))
	ingest(ctx, t, svc, hook("SubagentStop", "", ""))
	assert.Nil(t, store.sessions["s1"].EndedAt)
	ingest(ctx, t, svc, hook("Stop", "", ""))
	ingest(ctx, t, svc, hook("SubagentStop", "", ""))
	assert.NotNil(t, store.sessions["s1"].EndedAt)
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	assert.Nil(t, store.sessions["s1"].EndedAt, "the session went on")
}

// A Notification is the agent calling for the person: it is remembered as the
// last hook (so the session reads "waiting for you") but does not revive a
// turn that already ended.
func TestService_NotificationIsRememberedAndKeepsEndedTurn(t *testing.T) {
	store := newMemStore()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	svc := newSvc(t, store, task)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	ingest(ctx, t, svc, hook("Notification", "", ""))
	assert.Equal(t, "Notification", store.sessions["s1"].LastHook)
	assert.True(t, store.sessions["s1"].AsksOwner())

	ingest(ctx, t, svc, hook("Stop", "", ""))
	ingest(ctx, t, svc, hook("Notification", "", ""))
	assert.NotNil(t, store.sessions["s1"].EndedAt, "a notification does not reopen an ended turn")
}

func TestService_ScopedTokenDoesNotLinkTaskOutsideItsAreas(t *testing.T) {
	store := newMemStore()
	work := &taskmodel.Task{ID: bson.NewObjectID(), Key: "WORK-1", ProjectID: bson.NewObjectID()}
	home := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: bson.NewObjectID()}
	svc := newSvc(t, store, work, home)
	ctx := tenant.Set(context.Background(), "u1")
	ctx = areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work.ProjectID}})

	res := ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "DEMO-1"))
	assert.Empty(t, res.TaskKey, "outside the areas: stored raw, not an error")
	assert.Nil(t, store.sessions["s1"].TaskID)
	assert.NotNil(t, store.events[0].ExpireAt)

	res = ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "WORK-1"))
	assert.Equal(t, "WORK-1", res.TaskKey)
}

func TestService_FailedClaimDoesNotBind(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"})
	ctx := tenant.Set(context.Background(), "u1")
	p := hook("PostToolUse", model.ToolClaimTask, "HERO-1")
	p["tool_response"] = map[string]any{"isError": true}
	ingest(ctx, t, svc, p)
	assert.Nil(t, store.sessions["s1"].TaskID)
}

func TestService_MissingSessionIDIsValidation(t *testing.T) {
	svc := newSvc(t, newMemStore())
	_, err := svc.Ingest(tenant.Set(context.Background(), "u1"), &agentevent.IngestInput{Payload: map[string]any{"hook_event_name": "Stop"}})
	var xe *errx.Error
	require.ErrorAs(t, err, &xe)
	assert.Equal(t, errx.KindValidation, xe.Kind())
}

func TestService_Config_Validate(t *testing.T) {
	_, err := service.New(service.Config{})
	assert.Error(t, err)
}

// Through the ingest path: an ask_owner call (failed or not) is only a
// PostToolUse in the hook log, so it does not by itself make the session
// "waiting"; once the silence passes the limit the hook-only estimate says
// stuck, and only the question stored on the task turns that into waiting
// (see the sessions list tests).
func TestService_AskOwnerHookAloneIsNotWaiting(t *testing.T) {
	store := newMemStore()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	svc := newSvc(t, store, task)
	ctx := tenant.Set(context.Background(), "u1")
	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	ingest(ctx, t, svc, hook("PostToolUse", "mcp__plugin_iamhero_iamhero__ask_owner", ""))

	s := store.sessions["s1"]
	assert.False(t, s.AsksOwner())
	later := s.LastEventAt.Add(time.Hour)
	assert.Equal(t, model.EstimateStuck, model.EstimateOf(s, later, 15*time.Minute))
}
