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

// memStore is an in-memory agentevent.Storage with the same session
// semantics as the Mongo one (upsert, unset on unbind).
type memStore struct {
	events   []*model.Event
	sessions map[string]*model.Session
}

func newMemStore() *memStore { return &memStore{sessions: map[string]*model.Session{}} }

func (m *memStore) InsertEvent(_ context.Context, e *model.Event) error {
	m.events = append(m.events, e)
	return nil
}

func (m *memStore) FindSession(_ context.Context, id string) (*model.Session, error) {
	if s, ok := m.sessions[id]; ok {
		cp := *s
		return &cp, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

func (m *memStore) SessionsForTasks(_ context.Context, ids []bson.ObjectID) ([]model.Session, error) {
	var out []model.Session
	for _, s := range m.sessions {
		for _, id := range ids {
			if s.TaskID != nil && *s.TaskID == id {
				out = append(out, *s)
			}
		}
	}
	return out, nil
}

func (m *memStore) RecentEvents(_ context.Context, id bson.ObjectID, hook string, limit int) ([]model.Event, error) {
	var out []model.Event
	for i := len(m.events) - 1; i >= 0 && len(out) < limit; i-- {
		e := m.events[i]
		if e.TaskID != nil && *e.TaskID == id && (hook == "" || e.HookEvent == hook) {
			out = append(out, *e)
		}
	}
	return out, nil
}

func (m *memStore) EventTimes(_ context.Context, id bson.ObjectID, since time.Time, _ int) ([]time.Time, error) {
	var out []time.Time
	for i := len(m.events) - 1; i >= 0; i-- {
		if e := m.events[i]; e.TaskID != nil && *e.TaskID == id && !e.ReceivedAt.Before(since) {
			out = append(out, e.ReceivedAt)
		}
	}
	return out, nil
}

func (m *memStore) ApplySession(_ context.Context, u *model.SessionUpdate) error {
	s, ok := m.sessions[u.SessionID]
	if !ok {
		s = &model.Session{SessionID: u.SessionID, CreatedAt: u.At}
		m.sessions[u.SessionID] = s
	}
	s.LastEventAt = u.At
	if u.PluginVersion != "" {
		s.PluginVersion = u.PluginVersion
	}
	if u.Machine != "" {
		s.Machine = u.Machine
	}
	if u.LastTool != "" {
		s.LastTool = u.LastTool
	}
	switch {
	case u.Bind != nil:
		id := u.Bind.TaskID
		s.TaskID, s.TaskKey = &id, u.Bind.TaskKey
	case u.Unbind:
		s.TaskID, s.TaskKey = nil, ""
	}
	switch {
	case u.EndedAt != nil:
		s.EndedAt = u.EndedAt
	case u.Reopen:
		s.EndedAt = nil
	}
	return nil
}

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

func TestService_StopEndsSessionAndNextEventReopens(t *testing.T) {
	store := newMemStore()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	svc := newSvc(t, store, task)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	ingest(ctx, t, svc, hook("Stop", "", ""))
	require.NotNil(t, store.sessions["s1"].EndedAt)
	assert.NotNil(t, store.sessions["s1"].TaskID, "Stop keeps the binding")

	ingest(ctx, t, svc, hook("UserPromptSubmit", "", ""))
	assert.Nil(t, store.sessions["s1"].EndedAt, "a later event reopens the session")

	ingest(ctx, t, svc, hook("SessionEnd", "", ""))
	assert.NotNil(t, store.sessions["s1"].EndedAt)
	assert.Nil(t, store.sessions["s1"].TaskID, "SessionEnd clears the binding")
}

func TestService_ScopedTokenDoesNotLinkTaskOutsideItsAreas(t *testing.T) {
	store := newMemStore()
	work := &taskmodel.Task{ID: bson.NewObjectID(), Key: "WORK-1", ProjectID: bson.NewObjectID()}
	home := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HOME-1", ProjectID: bson.NewObjectID()}
	svc := newSvc(t, store, work, home)
	ctx := tenant.Set(context.Background(), "u1")
	ctx = areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work.ProjectID}})

	res := ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HOME-1"))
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

func (m *memStore) MachinePluginVersion(_ context.Context, machine, version string) (seen bool, last string, err error) {
	var lastAt time.Time
	for _, s := range m.sessions {
		if s.Machine != machine || s.PluginVersion == "" {
			continue
		}
		if s.PluginVersion == version {
			seen = true
		}
		if s.LastEventAt.After(lastAt) || last == "" {
			last, lastAt = s.PluginVersion, s.LastEventAt
		}
	}
	return seen, last, nil
}
