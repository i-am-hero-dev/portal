package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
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

// Two requests with one token and different X-Iamhero-Session headers act
// as two actors (claims are held per actor id); without the header the
// actor is the token, as before.
func TestMiddleware_SessionHeaderMakesSeparateActors(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	app := fiber.New()
	app.Use(handlers.Middleware(svc, noProjects{}))
	app.Get("/api/v1/tasks", func(c fiber.Ctx) error {
		a := actor.FromContext(c.Context(), "none")
		return c.SendString(a.ID + "|" + a.Name)
	})
	tok, plain, err := svc.Create(tenant.Set(context.Background(), "u1"), &apitoken.CreateInput{Name: "MCP", Scopes: []string{"tasks:read"}, ActorType: "agent"})
	require.NoError(t, err)
	as := func(session string) (id, name string) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		if session != "" {
			req.Header.Set(handlers.SessionHeader, session)
		}
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		id, name, _ = strings.Cut(string(b), "|")
		return id, name
	}
	idA, nameA := as("378620-100")
	idB, nameB := as("378620-200")
	idNone, nameNone := as("")
	require.Equal(t, tok.ID.Hex()+"#378620-100", idA)
	require.NotEqual(t, idA, idB, "two sessions are two holders")
	require.True(t, strings.HasSuffix(nameA, " · session 378620-100"), nameA)
	require.True(t, strings.HasSuffix(nameB, " · session 378620-200"), nameB)
	require.Equal(t, tok.ID.Hex(), idNone)
	require.NotContains(t, nameNone, "session")
}
