package view

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	evmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The fakes embed the interfaces and implement only what the sheet and the
// liveness line call; anything else would panic on the nil embedded value,
// which keeps the test honest about what the handler reads.
type fakeTasks struct {
	task.Service
	t *model.Task
}

func (f fakeTasks) GetByID(context.Context, string) (*model.Task, error) { return f.t, nil }

func (f fakeTasks) ListSubtasks(context.Context, string) ([]*model.Task, error) { return nil, nil }

type fakeComments struct{ task.CommentService }

func (fakeComments) ListByTask(context.Context, string) ([]*model.Comment, error) { return nil, nil }

type fakeEvents struct{ taskID bson.ObjectID }

func (f fakeEvents) LivenessFor(context.Context, []bson.ObjectID) (evmodel.LivenessMap, error) {
	return evmodel.LivenessMap{f.taskID: {State: evmodel.LivenessActive, LastEventAt: utc.Now(), LastTool: "Bash", Sessions: 1}}, nil
}

func (fakeEvents) FeedFor(context.Context, bson.ObjectID) (evmodel.Feed, error) {
	return evmodel.Feed{Recent: []evmodel.Activity{{At: utc.Now(), Hook: "PostToolUse", Tool: "Bash", Summary: "go test"}}}, nil
}

type fakeTranscripts struct{}

func (fakeTranscripts) SessionsForTask(context.Context, bson.ObjectID) ([]evmodel.SessionSummary, error) {
	return []evmodel.SessionSummary{{SessionID: "s1", Machine: "mac", StartedAt: utc.Now().Add(-time.Hour), LastAt: utc.Now(), Turns: 3, TotalTurns: 3}}, nil
}

func (fakeTranscripts) Turns(context.Context, *evmodel.TurnsQuery) (*evmodel.TurnsPage, error) {
	return &evmodel.TurnsPage{}, nil
}

func get(t *testing.T, app *fiber.App, path string) string {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	require.Equal(t, 200, resp.StatusCode, path)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

// A task with a bound session shows the freshness dot on every card that
// only exists with agent data: the liveness line, the Agent tab and the
// Sessions tab; the Activity log and the Report card carry theirs always.
func TestCommentHandler_BoundSessionRendersFreshDots(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "HERO-1", Title: "t"}
	h := NewCommentHandler(fakeComments{}, fakeTasks{t: tk}, zap.NewNop(),
		WithAgentEvents(fakeEvents{taskID: tk.ID}), WithTranscripts(fakeTranscripts{}))
	app := fiber.New()
	h.RegisterRoutes(app)
	base := "/tasks/" + tk.ID.Hex()

	live := get(t, app, base+"/live")
	assert.Contains(t, live, `data-fresh-target="#task-live"`)

	agent := get(t, app, base+"/sheet?tab=agent")
	assert.Contains(t, agent, `data-fresh-target="#task-sheet"`)
	assert.Contains(t, agent, `aria-label="Refresh this card"`)
	assert.Contains(t, agent, "agent-activity-"+tk.ID.Hex())

	sessions := get(t, app, base+"/sheet?tab=sessions")
	assert.Contains(t, sessions, `id="fresh-tip-sessions"`)

	activity := get(t, app, base+"/sheet?tab=activity&part=log")
	assert.Contains(t, activity, `data-fresh-target="#task-log"`)
}
