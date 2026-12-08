package handlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/handlers"
)

type sessions map[string]*eventmodel.Session

func (s sessions) FindSession(_ context.Context, id string) (*eventmodel.Session, error) {
	if v, ok := s[id]; ok {
		return v, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

type inbox struct{ msgs []agentmsg.Message }

func (i *inbox) ForHook(_ context.Context, _ bson.ObjectID) ([]agentmsg.Message, error) {
	out := i.msgs
	i.msgs = nil // acked
	return out, nil
}

func get(t *testing.T, app *fiber.App, url string) (int, handlers.PendingResponse) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(fiber.MethodGet, url, nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var out handlers.PendingResponse
	if resp.StatusCode == 200 {
		require.NoError(t, json.Unmarshal(b, &out))
	}
	return resp.StatusCode, out
}

func TestPending_BoundSessionGetsContextOnce(t *testing.T) {
	tid := bson.NewObjectID()
	in := &inbox{msgs: []agentmsg.Message{{TaskKey: "HERO-93", Kind: agentmsg.KindComment, Text: "check the hook", By: "the owner"}}}
	app := fiber.New()
	handlers.New(sessions{"s1": {TaskID: &tid}, "s2": {}}, in).RegisterRoutes(app)

	code, out := get(t, app, "/api/v1/agent-messages?session_id=s1")
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, out.Count)
	assert.Contains(t, out.Context, "HERO-93: the owner commented: check the hook")
	assert.Contains(t, out.Context, "not typed here")

	_, out = get(t, app, "/api/v1/agent-messages?session_id=s1")
	assert.Empty(t, out.Context, "shown once")

	_, out = get(t, app, "/api/v1/agent-messages?session_id=s2")
	assert.Zero(t, out.Count, "unbound session")
	_, out = get(t, app, "/api/v1/agent-messages?session_id=nope")
	assert.Zero(t, out.Count, "unknown session")
	code, _ = get(t, app, "/api/v1/agent-messages")
	assert.NotEqual(t, 200, code)
}
