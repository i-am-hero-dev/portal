package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/admin/handlers"
	"iamhero.dev/internal/admin/model"
	adminservice "iamhero.dev/internal/admin/service"
	"iamhero.dev/internal/apitoken"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenservice "iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	authmw "iamhero.dev/internal/auth/middleware"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// fakeStore is an in-memory admin.Storage; the real service sits on top so
// the level validation is the production one.
type fakeStore struct {
	sum   *model.Summary
	users map[string]*model.User
}

func (f *fakeStore) Summary(context.Context, time.Time) (*model.Summary, error) { return f.sum, nil }

func (f *fakeStore) ListUsers(_ context.Context, part string, _ int) ([]model.User, error) {
	var out []model.User
	for _, u := range f.users {
		if strings.Contains(strings.ToLower(u.Email), strings.ToLower(part)) {
			out = append(out, *u)
		}
	}
	return out, nil
}

func (f *fakeStore) SetRateTier(_ context.Context, id string, t bmodel.RateTier) (*model.User, error) {
	u, ok := f.users[id]
	if !ok {
		return nil, errx.NotFound("user not found")
	}
	u.RateTier = t
	return u, nil
}

func (f *fakeStore) RateTierOf(context.Context, string) (bmodel.RateTier, error) {
	return bmodel.RateSimple, nil
}

var store = &fakeStore{}

type noProjects struct{}

func (noProjects) ProjectIDsInAreas(context.Context, []string) ([]bson.ObjectID, error) {
	return nil, nil
}

// newApp wires the real order of the hub: session, token middleware, then the
// admin gate. A request with X-Test-User acts as that signed-in user.
func newApp(t *testing.T) (*fiber.App, *tokenservice.Service) {
	t.Helper()
	tokens, err := tokenservice.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sessionHandler, _ := session.NewWithStore()
	app.Use(sessionHandler)
	app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			c.SetContext(tenant.Set(c.Context(), u))
			if a := c.Get("X-Test-Areas"); a != "" {
				c.SetContext(areascope.With(c.Context(), &areascope.Scope{Areas: strings.Split(a, ",")}))
			}
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
		}
		return c.Next()
	})
	app.Use(tokenhandlers.Middleware(tokens, noProjects{}))
	email := func(_ context.Context, id string) (string, error) {
		return map[string]string{"owner": "Owner@Example.com", "other": "bob@example.org"}[id], nil
	}
	gate := handlers.Gate([]string{"owner@example.com"}, email)
	store = &fakeStore{
		sum: &model.Summary{Users: 2, NewUsers7d: 1, Active7d: 1, Runs7d: 41, Runners: 3, Tokens: 37, Attachments: 235},
		users: map[string]*model.User{
			"u1": {ID: "u1", Email: "alice@example.org", RateTier: bmodel.RateSimple},
			"u2": {ID: "u2", Email: "<img src=x onerror=alert(1)>@example.org", RateTier: bmodel.RateAdvanced},
		},
	}
	svc, err := adminservice.New(store)
	require.NoError(t, err)
	handlers.New(svc, gate, zap.NewNop()).RegisterRoutes(app)
	return app, tokens
}

func get(t *testing.T, app *fiber.App, path string, hdr map[string]string) (status int, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

// Only the owner's browser session opens /admin; everyone else, including a
// token of the owner's own account, gets 404.
func TestAdmin_OnlyOwnerOpens(t *testing.T) {
	app, tokens := newApp(t)
	_, tok, err := tokens.Create(tenant.Set(context.Background(), "owner"), &apitoken.CreateInput{Name: "t", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "Admin")
	require.Contains(t, body, "235")

	for name, hdr := range map[string]map[string]string{
		"non-owner":             {"X-Test-User": "other"},
		"not signed in":         nil,
		"owner, area-limited":   {"X-Test-User": "owner", "X-Test-Areas": "home"},
		"owner's API token":     {"Authorization": "Bearer " + tok},
		"owner session + token": {"X-Test-User": "owner", "Authorization": "Bearer " + tok},
		"bogus token":           {"Authorization": "Bearer ihr_bogus"},
	} {
		status, page := get(t, app, "/admin", hdr)
		require.Equal(t, http.StatusNotFound, status, name)
		require.NotContains(t, page, "235", name)
	}
	code, _ = get(t, app, "/admin/anything", map[string]string{"Authorization": "Bearer " + tok})
	require.Equal(t, http.StatusNotFound, code)
}

// With no owner list configured nobody opens the page.
func TestAdmin_NoOwnersConfigured_Closed(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	sessionHandler, _ := session.NewWithStore()
	app.Use(sessionHandler)
	app.Use(func(c fiber.Ctx) error {
		session.FromContext(c).Set(authmw.SessionKeyUserID, "owner")
		return c.Next()
	})
	gate := handlers.Gate(nil, func(context.Context, string) (string, error) { return "owner@example.com", nil })
	svc, err := adminservice.New(&fakeStore{sum: &model.Summary{}})
	require.NoError(t, err)
	handlers.New(svc, gate, zap.NewNop()).RegisterRoutes(app)
	code, _ := get(t, app, "/admin", nil)
	require.Equal(t, http.StatusNotFound, code)
}

func post(t *testing.T, app *fiber.App, path, form string, hdr map[string]string) (status int, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

// The Users panel lists accounts with their level, escapes what an e-mail
// holds, and narrows by a part of the e-mail.
func TestAdmin_UsersPanel_ListsEscapesAndFilters(t *testing.T) {
	app, _ := newApp(t)
	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "alice@example.org")
	require.Contains(t, body, "300 requests a minute per token")
	require.Contains(t, body, "1200 requests a minute per token")
	require.NotContains(t, body, "<img src=x", "an e-mail is never live markup")

	code, body = get(t, app, "/admin?q=ALICE", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "alice@example.org")
	require.NotContains(t, body, `id="user-u2"`, "the other user is filtered out")
}

// Only the owner switches a level; a non-owner and a token get 404 and
// nothing changes.
func TestAdmin_SetRateTier_OwnerSwitches_OthersGet404(t *testing.T) {
	app, tokens := newApp(t)
	_, tok, err := tokens.Create(tenant.Set(context.Background(), "owner"), &apitoken.CreateInput{Name: "t", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	for name, hdr := range map[string]map[string]string{
		"non-owner":   {"X-Test-User": "other"},
		"not in":      nil,
		"owner token": {"Authorization": "Bearer " + tok},
	} {
		status, _ := post(t, app, "/admin/users/u1/rate-tier", "tier=advanced", hdr)
		require.Equal(t, http.StatusNotFound, status, name)
		require.Equal(t, bmodel.RateSimple, store.users["u1"].RateTier, name)
	}

	status, body := post(t, app, "/admin/users/u1/rate-tier", "tier=advanced", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, bmodel.RateAdvanced, store.users["u1"].RateTier)
	require.Contains(t, body, `id="user-u1"`, "the answer is the user's row")
	require.Contains(t, body, "make simple", "the button now offers the other level")
}

func TestAdmin_SetRateTier_BadValueIs422_UnknownUserIs404(t *testing.T) {
	app, _ := newApp(t)
	owner := map[string]string{"X-Test-User": "owner"}
	for _, form := range []string{"tier=turbo", "tier=", "", "tier=ADVANCED"} {
		status, body := post(t, app, "/admin/users/u1/rate-tier", form, owner)
		require.Equal(t, http.StatusUnprocessableEntity, status, form)
		require.Contains(t, body, "simple or advanced")
		require.Equal(t, bmodel.RateSimple, store.users["u1"].RateTier, form)
	}
	status, _ := post(t, app, "/admin/users/nope/rate-tier", "tier=advanced", owner)
	require.Equal(t, http.StatusNotFound, status)
}
