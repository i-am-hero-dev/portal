package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/handlers"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type stuckList struct{}

func (stuckList) ListSessions(context.Context) ([]model.SessionRow, error) { return nil, nil }
func (stuckList) GetSession(context.Context, string) (*model.SessionRow, error) {
	return &model.SessionRow{Session: model.Session{SessionID: "s1", TaskKey: "DEMO-1"}}, nil
}
func (stuckList) SessionsWithProjects(context.Context, []string) ([]model.SessionRow, error) {
	return nil, nil
}
func (stuckList) SetTitle(context.Context, string, string) error { return nil }

// boardOf is the board of a page that only has a list.
func boardOf(l agentevent.SessionList) *service.SessionBoard { return &service.SessionBoard{List: l} }

type stuckMsgs struct{}

func (stuckMsgs) SendToSession(context.Context, string, string, string) (*agentmsg.Message, error) {
	return nil, nil
}

func (stuckMsgs) SessionHistories(context.Context, []string, int) (map[string][]agentmsg.Message, error) {
	return nil, nil
}

type recordedActions struct {
	nudged, released []string
	err              error
}

func (r *recordedActions) Nudge(_ context.Context, sid, key string) error {
	r.nudged = append(r.nudged, sid+" "+key)
	return r.err
}

func (r *recordedActions) ReleaseTask(_ context.Context, sid, key string) error {
	r.released = append(r.released, sid+" "+key)
	return r.err
}

func stuckApp(a handlers.StuckActions) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h := handlers.NewAllSessions(stuckList{}, boardOf(stuckList{}), stuckMsgs{})
	if a != nil {
		h = h.WithStuckActions(a)
	}
	h.RegisterRoutes(app)
	return app
}

func postStuck(t *testing.T, app *fiber.App, path string, htmx bool) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(url.Values{"task": {"DEMO-1"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode
}

func TestStuck_ActionsRunFromThePageWithTheTaskTheOwnerSaw(t *testing.T) {
	a := &recordedActions{}
	app := stuckApp(a)
	assert.Equal(t, http.StatusOK, postStuck(t, app, "/sessions/s1/stuck/nudge", true))
	assert.Equal(t, http.StatusOK, postStuck(t, app, "/sessions/s1/stuck/release", true))
	assert.Equal(t, []string{"s1 DEMO-1"}, a.nudged)
	assert.Equal(t, []string{"s1 DEMO-1"}, a.released)
}

// A form posted from another site carries no HX-Request header and must not
// be able to message a session or free a task.
func TestStuck_RefusesWithoutHtmxHeader(t *testing.T) {
	a := &recordedActions{}
	assert.Equal(t, http.StatusForbidden, postStuck(t, stuckApp(a), "/sessions/s1/stuck/nudge", false))
	assert.Empty(t, a.nudged)
}

func TestStuck_ErrorsReachTheOwnerAndBadIDsAreRefused(t *testing.T) {
	a := &recordedActions{err: errx.Conflict("session s1 has ended")}
	assert.Equal(t, http.StatusConflict, postStuck(t, stuckApp(a), "/sessions/s1/stuck/nudge", true))
	assert.Equal(t, http.StatusUnprocessableEntity, postStuck(t, stuckApp(&recordedActions{}), "/sessions/a$b/stuck/nudge", true))
	assert.Equal(t, http.StatusNotFound, postStuck(t, stuckApp(nil), "/sessions/s1/stuck/nudge", true))
}
