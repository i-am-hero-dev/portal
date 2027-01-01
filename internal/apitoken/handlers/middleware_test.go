package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// newApp mounts the middleware and an echo handler reporting tenant+actor.
func newApp(t *testing.T) (*fiber.App, *service.Service) {
	t.Helper()
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var de *errx.Error
		if errors.As(err, &de) {
			switch de.Kind() {
			case errx.KindForbidden:
				return c.SendStatus(http.StatusForbidden)
			case errx.KindUnauthorized:
				return c.SendStatus(http.StatusUnauthorized)
			}
		}
		return c.SendStatus(http.StatusInternalServerError)
	}})
	app.Use(handlers.Middleware(svc, noProjects{}))
	echo := func(c fiber.Ctx) error {
		a := actor.FromContext(c.Context(), "none")
		return c.SendString(tenant.Get(c.Context()) + "|" + string(a.Type))
	}
	app.Get("/api/v1/tasks", echo)
	app.Get("/api/v1/owner", func(c fiber.Ctx) error { return c.SendString(actor.Owner(c.Context())) })
	app.Post("/api/v1/tasks", echo)
	app.Put("/api/billing/subscription/tier", echo)
	app.Delete("/api/v1/tasks/:id", echo)
	app.Delete("/api/v1/tasks/:id/claim", echo)
	app.Delete("/api/projects/:id", echo)
	return app, svc
}

func call(t *testing.T, app *fiber.App, method, path, token string) (status int, body string) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 256)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n])
}

// A write token cannot delete a whole project or task over REST (HERO-264);
// releasing a claim and other deletes stay open to it.
func TestMiddleware_TokensCannotDeleteProjectsOrTasks(t *testing.T) {
	app, svc := newApp(t)
	_, writer, err := svc.Create(tenant.Set(context.Background(), "u1"), &apitoken.CreateInput{Name: "w", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	for _, path := range []string{"/api/v1/tasks/abc", "/api/projects/abc", "/API/V1/Tasks/abc/"} {
		code, _ := call(t, app, http.MethodDelete, path, writer)
		assert.Equal(t, http.StatusForbidden, code, path)
	}
	code, _ := call(t, app, http.MethodDelete, "/api/v1/tasks/abc/claim", writer)
	assert.Equal(t, http.StatusOK, code, "releasing a claim is not a delete of the task")
}

func TestMiddleware(t *testing.T) {
	app, svc := newApp(t)
	ctx := tenant.Set(context.Background(), "u1")
	_, readOnly, err := svc.Create(ctx, &apitoken.CreateInput{Name: "r", Scopes: []string{"tasks:read"}, ActorType: "agent"})
	require.NoError(t, err)
	_, writer, err := svc.Create(ctx, &apitoken.CreateInput{Name: "w", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	code, body := call(t, app, http.MethodGet, "/api/v1/tasks", readOnly)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "u1|agent", body)

	code, _ = call(t, app, http.MethodPost, "/api/v1/tasks", readOnly)
	assert.Equal(t, http.StatusForbidden, code, "read-only token cannot write")

	code, body = call(t, app, http.MethodPost, "/api/v1/tasks", writer)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "u1|user", body)

	code, _ = call(t, app, http.MethodPut, "/api/billing/subscription/tier", writer)
	assert.Equal(t, http.StatusForbidden, code, "tokens never reach billing")

	code, _ = call(t, app, http.MethodGet, "/api/v1/tasks", "ihr_bogus")
	assert.Equal(t, http.StatusUnauthorized, code)

	code, body = call(t, app, http.MethodGet, "/api/v1/tasks", "")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "|user", body, "no header: request passes through unauthenticated")
}

// noProjects resolves every area to no projects (the tests here do not use
// area-limited tokens).
type noProjects struct{}

func (noProjects) ProjectIDsInAreas(_ context.Context, _ []string) ([]bson.ObjectID, error) {
	return nil, nil
}
