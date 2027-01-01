package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// A bearer token decides the actor even when the request also carries a valid
// session cookie: the person the cookie names must not leak into a token
// request, or a token-backed list would be filtered as that person.
func TestMiddleware_BearerWithCookieHasNoPerson(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	app := fiber.New()
	// Stands in for TenantInjection, which runs before the token middleware
	// and reads the cookie.
	app.Use(func(c fiber.Ctx) error {
		if c.Get("Cookie") != "" {
			c.SetContext(actor.WithPerson(c.Context(), "alice"))
		}
		return c.Next()
	})
	app.Use(handlers.Middleware(svc, noProjects{}))
	app.Get("/api/v1/tasks", func(c fiber.Ctx) error { return c.SendString("person=" + actor.Person(c.Context())) })

	_, tok, err := svc.Create(tenantCtx("u1"), &apitoken.CreateInput{Name: "w", Scopes: []string{"tasks:read"}, ActorType: "agent"})
	require.NoError(t, err)

	get := func(bearer, cookie string) string {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		return string(buf[:n])
	}
	assert.Equal(t, "person=", get(tok, "session=valid"), "bearer plus cookie: no person")
	assert.Equal(t, "person=", get(tok, ""), "bearer alone: no person")
	assert.Equal(t, "person=alice", get("", "session=valid"), "cookie alone: the person stays")
}

func tenantCtx(id string) context.Context {
	return tenant.Set(context.Background(), id)
}
