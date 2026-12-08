package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type sessTasks struct {
	task.Service
	t *taskmodel.Task
}

func (s sessTasks) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	if key != s.t.Key {
		return nil, errx.NotFound("task not found")
	}
	return s.t, nil
}

type fakeTranscripts struct {
	list []model.SessionSummary
	page *model.TurnsPage
	got  *model.TurnsQuery
}

func (f *fakeTranscripts) SessionsForTask(context.Context, bson.ObjectID) ([]model.SessionSummary, error) {
	return f.list, nil
}

func (f *fakeTranscripts) Turns(_ context.Context, q *model.TurnsQuery) (*model.TurnsPage, error) {
	f.got = q
	return f.page, nil
}

func sessionServer(f *fakeTranscripts) *Server {
	return &Server{cfg: Config{
		Tasks:       sessTasks{t: &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}},
		Transcripts: f, Logger: zap.NewNop(),
	}}
}

func TestListTaskSessions(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	f := &fakeTranscripts{list: []model.SessionSummary{{
		SessionID: "s1", Machine: "mac", StartedAt: at, LastAt: at.Add(time.Hour), Turns: 3, TotalTurns: 9, State: model.LivenessPaused,
	}}}
	_, out, err := sessionServer(f).listTaskSessions(context.Background(), nil, ListTaskSessionsIn{TaskKey: "HERO-1"})
	require.NoError(t, err)
	assert.Equal(t, ListTaskSessionsOut{TaskKey: "HERO-1", Sessions: []SessionView{{
		SessionID: "s1", Machine: "mac", StartedAt: "2026-11-26T10:00:00Z", LastAt: "2026-11-26T11:00:00Z",
		Turns: 3, TotalTurns: 9, State: "paused",
	}}}, out)

	_, _, err = sessionServer(f).listTaskSessions(context.Background(), nil, ListTaskSessionsIn{TaskKey: "NOPE-1"})
	assert.Error(t, err, "a task outside the token's areas is not found")

	_, out, err = sessionServer(&fakeTranscripts{}).listTaskSessions(context.Background(), nil, ListTaskSessionsIn{TaskKey: "HERO-1"})
	require.NoError(t, err)
	assert.NotNil(t, out.Sessions, "an empty list is [] not null")
}

func TestGetSessionTranscript_CapsTextAndLimit(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	f := &fakeTranscripts{page: &model.TurnsPage{Total: 2, Offset: 0, Next: 1, Turns: []model.Turn{
		{At: at, Role: model.RoleAssistant, Text: strings.Repeat("я", 5000)},
		{At: at, Role: model.RoleTool, Tool: "mcp__iamhero__claim_task", Input: `{"task_key":"HERO-1"}`, Sidechain: true},
	}}}
	_, out, err := sessionServer(f).getSessionTranscript(context.Background(), nil,
		GetSessionTranscriptIn{SessionID: "s1", TaskKey: "HERO-1", Limit: 5000})
	require.NoError(t, err)
	assert.Equal(t, 100, f.got.Limit, "the page size is capped")
	assert.Equal(t, "HERO-1", f.got.TaskKey)
	require.Len(t, out.Turns, 2)
	assert.Len(t, []rune(out.Turns[0].Text), sessionTextMax)
	assert.True(t, out.Turns[0].TextTruncated)
	assert.Equal(t, "claim_task", out.Turns[1].Tool)
	assert.True(t, out.Turns[1].Sidechain)
	assert.Equal(t, 1, out.NextOffset)

	_, _, err = sessionServer(f).getSessionTranscript(context.Background(), nil, GetSessionTranscriptIn{})
	assert.Error(t, err, "session_id is required")
}

func TestSessionTools_NeedReadScope(t *testing.T) {
	ctx := tokenhandlers.WithToken(context.Background(), &tokenmodel.Token{Scopes: []string{"other:scope"}})
	s := sessionServer(&fakeTranscripts{})
	_, _, err := s.listTaskSessions(ctx, nil, ListTaskSessionsIn{TaskKey: "HERO-1"})
	assert.Error(t, err)
	_, _, err = s.getSessionTranscript(ctx, nil, GetSessionTranscriptIn{SessionID: "s1"})
	assert.Error(t, err)
}
