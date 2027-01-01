package handlers_test

import (
	"context"
	"io"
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
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// The API tokens page lists hand-made and assistant tokens, never the ones
// `iamhero login` minted: those are on the Computers page.
func TestTokensPage_LeavesComputerTokensToTheComputersPage(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	mk := func(name, purpose string) {
		_, _, err = svc.Create(ctx, &apitoken.CreateInput{Name: name, Scopes: []string{"tasks:read"}, ActorType: "user", Purpose: purpose})
		require.NoError(t, err)
	}
	mk("backup script", "")
	mk("Assistant", apitoken.PurposeAssistant)
	mk("hook @ MacBook", apitoken.PurposeComputer)
	mk(`<img src=x onerror=alert(1)>`, "")

	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "u1"))
		return c.Next()
	})
	handlers.New(svc, noAreas{}, zap.NewNop()).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/settings/tokens", http.NoBody), dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	body := string(raw)

	assert.Contains(t, body, "backup script")
	assert.Contains(t, body, "Assistant", "assistant tokens stay on this page")
	assert.NotContains(t, body, "hook @ MacBook")
	assert.Contains(t, body, "3 active")
	assert.NotContains(t, body, "<img src=x")
	assert.Contains(t, body, "&lt;img src=x")
}
