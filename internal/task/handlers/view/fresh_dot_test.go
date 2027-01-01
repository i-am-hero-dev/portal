package view

import (
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	evmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// boundSession is the liveness, feed and transcript reads of a task that one session works on.
func boundSession(t *testing.T, id bson.ObjectID) (*eventmocks.Reader, *eventmocks.TranscriptReader) {
	t.Helper()
	events, transcripts := eventmocks.NewReader(t), eventmocks.NewTranscriptReader(t)
	events.EXPECT().LivenessFor(mock.Anything, []bson.ObjectID{id}).
		Return(evmodel.LivenessMap{id: {State: evmodel.LivenessActive, LastEventAt: utc.Now(), LastTool: "Bash", Sessions: 1}}, nil).Maybe()
	events.EXPECT().FeedFor(mock.Anything, id).
		Return(evmodel.Feed{Recent: []evmodel.Activity{{At: utc.Now(), Hook: "PostToolUse", Tool: "Bash", Summary: "go test"}}}, nil).Maybe()
	sessions := []evmodel.SessionSummary{{SessionID: "s1", Machine: "mac", StartedAt: utc.Now().Add(-time.Hour), LastAt: utc.Now(), Turns: 3, TotalTurns: 3}}
	transcripts.EXPECT().SessionsForTask(mock.Anything, id).Return(sessions, nil).Maybe()
	transcripts.EXPECT().SessionsForTasks(mock.Anything, []bson.ObjectID{id}).
		Return(map[bson.ObjectID][]evmodel.SessionSummary{id: sessions}, nil).Maybe()
	transcripts.EXPECT().Turns(mock.Anything, mock.Anything).Return(&evmodel.TurnsPage{}, nil).Maybe()
	return events, transcripts
}

func get(t *testing.T, app *fiber.App, path string) string {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil), dockertool.RequestLimit)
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
	events, transcripts := boundSession(t, tk.ID)
	h := NewCommentHandler(noComments(t, tk), oneTask(t, tk), zap.NewNop(), WithAgentEvents(events), WithTranscripts(transcripts))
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
