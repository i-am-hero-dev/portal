package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/handlers"
	"iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// fakeRoutes holds the rules of one project in memory.
type fakeRoutes struct{ routes []model.Route }

func (f *fakeRoutes) AddRoute(_ context.Context, _, kind, pattern string) (*model.Route, int, error) {
	r, err := model.NewRoute(kind, pattern)
	if err != nil {
		return nil, 0, err
	}
	r.ID = bson.NewObjectID()
	f.routes = append(f.routes, *r)
	return r, 7, nil
}

func (f *fakeRoutes) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	return &agentevent.RouteList{Routes: f.routes, Events: 3}, nil
}

func (f *fakeRoutes) DeleteRoute(context.Context, string, string) error { return nil }

func (f *fakeRoutes) AddRepo(ctx context.Context, pid, remote, label string) (*model.Route, int, error) {
	r, n, err := f.AddRoute(ctx, pid, model.RouteGitRemote, remote)
	if err != nil {
		return nil, 0, err
	}
	if label, err = model.RouteLabel(label); err != nil {
		return nil, 0, err
	}
	f.routes[len(f.routes)-1].Label = label
	r.Label = label
	return r, n, nil
}

func (f *fakeRoutes) RemoveRepo(context.Context, string, string) error { return nil }

func (f *fakeRoutes) ProposeRepo(context.Context, string, string, string, string) (*model.Route, error) {
	return nil, nil //nolint:nilnil // not used by the handler tests
}

// The directory methods are not used by the handler tests (the form posts
// through AddRoute).
func (f *fakeRoutes) AddDirectory(context.Context, string, string) (*model.Route, int, error) {
	return nil, 0, nil
}

func (f *fakeRoutes) ProposeDirectory(context.Context, string, string, string) (*model.Route, error) {
	return nil, nil //nolint:nilnil // not used by the handler tests
}

func (f *fakeRoutes) RemoveDirectory(context.Context, string, string) error { return nil }

// ConfirmRepo / RejectRepo act on the pending rule with the given id.
func (f *fakeRoutes) ConfirmRepo(_ context.Context, _, id string) (*model.Route, int, error) {
	for i := range f.routes {
		if f.routes[i].ID.Hex() == id && f.routes[i].IsPending() {
			f.routes[i].Status = ""
			return &f.routes[i], 5, nil
		}
	}
	return nil, 0, agentevent.ErrRouteNotFound
}

func (f *fakeRoutes) RejectRepo(_ context.Context, _, id string) error {
	for i := range f.routes {
		if f.routes[i].ID.Hex() == id && f.routes[i].IsPending() {
			f.routes = append(f.routes[:i], f.routes[i+1:]...)
			return nil
		}
	}
	return agentevent.ErrRouteNotFound
}

func routeApp(svc agentevent.Routes) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		if xe, ok := err.(*errx.Error); ok {
			return c.Status(errx.HTTPStatus(xe)).SendString(xe.Error())
		}
		return c.Status(500).SendString(err.Error())
	}})
	handlers.NewRoutes(svc).RegisterRoutes(app)
	return app
}

func postRule(t *testing.T, app *fiber.App, pid, kind, pattern string) (code int, html string) {
	t.Helper()
	form := url.Values{"kind": {kind}, "pattern": {pattern}}
	req := httptest.NewRequest(http.MethodPost, "/projects/"+pid+"/agent-routes", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func TestRouteHandler_AddShowsBackfillCount(t *testing.T) {
	app := routeApp(&fakeRoutes{})
	code, body := postRule(t, app, bson.NewObjectID().Hex(), model.RouteGitRemote, "git@github.com:a/b.git")
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "linked 7 events")
	assert.Contains(t, body, "github.com/a/b")
}

func TestRouteHandler_InvalidRuleIs422(t *testing.T) {
	app := routeApp(&fakeRoutes{})
	code, body := postRule(t, app, bson.NewObjectID().Hex(), model.RouteCwdPrefix, "relative/path")
	assert.Equal(t, 422, code)
	assert.Contains(t, body, "absolute path")
}

func TestRouteHandler_BadProjectID(t *testing.T) {
	app := routeApp(&fakeRoutes{})
	code, _ := postRule(t, app, "not-an-id", model.RouteGitRemote, "github.com/a/b")
	assert.Equal(t, 422, code)
}

// A pattern is typed by a person, but it is shown back in HTML: it must come out escaped.
func TestRouteHandler_PatternIsEscaped(t *testing.T) {
	f := &fakeRoutes{routes: []model.Route{{ID: bson.NewObjectID(), Kind: model.RouteGitRemote, Pattern: `<img src=x onerror=alert(1)>`}}}
	req := httptest.NewRequest(http.MethodGet, "/projects/"+bson.NewObjectID().Hex()+"/agent-routes", nil)
	resp, err := routeApp(f).Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "<img src=x")
}

// pendingFixture is a project with one pending repo; withCtx puts a token or the demo flag in the request context.
func pendingFixture() (f *fakeRoutes, ruleID string) {
	f = &fakeRoutes{routes: []model.Route{{ID: bson.NewObjectID(), Kind: model.RouteGitRemote,
		Pattern: "github.com/a/b", Status: model.RouteStatusPending, ProposedBy: "MCP · Claude Code"}}}
	return f, f.routes[0].ID.Hex()
}

func postAction(t *testing.T, f *fakeRoutes, rid, action string, withCtx func(context.Context) context.Context) (code int, body string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		if xe, ok := err.(*errx.Error); ok {
			return c.Status(errx.HTTPStatus(xe)).SendString(xe.Error())
		}
		return c.Status(500).SendString(err.Error())
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(withCtx(c.Context()))
		return c.Next()
	})
	handlers.NewRoutes(f).RegisterRoutes(app)
	req := httptest.NewRequest(http.MethodPost, "/projects/"+bson.NewObjectID().Hex()+"/agent-routes/"+rid+"/"+action, nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func session(ctx context.Context) context.Context { return ctx }

func TestRouteHandler_PendingRepoShowsConfirmAndReject(t *testing.T) {
	f, rid := pendingFixture()
	req := httptest.NewRequest(http.MethodGet, "/projects/"+bson.NewObjectID().Hex()+"/agent-routes", nil)
	resp, err := routeApp(f).Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	body := string(b)
	assert.Contains(t, body, "PENDING")
	assert.Contains(t, body, "proposed by MCP")
	assert.Contains(t, body, "/agent-routes/"+rid+"/confirm")
	assert.Contains(t, body, "/agent-routes/"+rid+"/reject")
	assert.NotContains(t, body, "t-att-del", "a pending repo has Confirm / Reject, not the delete cross")
}

func TestRouteHandler_SessionConfirmsAndRejects(t *testing.T) {
	f, rid := pendingFixture()
	code, body := postAction(t, f, rid, "confirm", session)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "linked 5 events")
	assert.False(t, f.routes[0].IsPending())

	f, rid = pendingFixture()
	code, body = postAction(t, f, rid, "reject", session)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "repo rejected")
	assert.Empty(t, f.routes)
}

func TestRouteHandler_ConfirmRefusedForTokenAndDemo(t *testing.T) {
	asToken := func(ctx context.Context) context.Context {
		return tokenhandlers.WithToken(ctx, &tokenmodel.Token{Name: "claude", ActorType: "agent"})
	}
	for name, withCtx := range map[string]func(context.Context) context.Context{"token": asToken, "demo": demomode.With} {
		for _, action := range []string{"confirm", "reject"} {
			f, rid := pendingFixture()
			code, _ := postAction(t, f, rid, action, withCtx)
			assert.Equal(t, 403, code, name+" "+action)
			assert.True(t, f.routes[0].IsPending(), name+" "+action+" must change nothing")
		}
	}
}

func TestRouteHandler_ConfirmUnknownRuleIs404(t *testing.T) {
	f, _ := pendingFixture()
	code, _ := postAction(t, f, bson.NewObjectID().Hex(), "confirm", session)
	assert.Equal(t, 404, code)
}
