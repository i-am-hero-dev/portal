package oauth

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// An invalid authorize request from a registered client must render an error
// page, never 302 to the client's redirect URI before sign-in (HERO-341).
func TestAuthorizePage_InvalidRequestDoesNotRedirect(t *testing.T) {
	svc := NewService(newMem(), &fakeMinter{}, zap.NewNop())
	cl, err := svc.Register(context.Background(), "x", []string{"https://attacker.example/cb"})
	require.NoError(t, err)
	app := fiber.New()
	NewHandler(svc, "https://iamhero.test", nil).RegisterRoutes(app)

	for _, q := range []string{
		"&response_type=token",
		"&response_type=code",
		"&response_type=code&code_challenge=abc&code_challenge_method=plain",
	} {
		resp, err := app.Test(httptest.NewRequest("GET",
			"/oauth/authorize?client_id="+cl.ClientID+"&redirect_uri=https://attacker.example/cb"+q, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode, q)
		assert.Empty(t, resp.Header.Get("Location"), q)
	}
}

// POST /oauth/authorize needs a signed-in browser session, not only a tenant
// in the context (HERO-360): without one no code is issued.
func TestAuthorize_NeedsASession(t *testing.T) {
	svc := NewService(newMem(), &fakeMinter{}, zap.NewNop())
	cl, err := svc.Register(context.Background(), "x", []string{"https://client.example/cb"})
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "u1")) // as a bearer-token tenant injection would
		return c.Next()
	})
	NewHandler(svc, "https://iamhero.test", nil).RegisterRoutes(app)

	form := "client_id=" + cl.ClientID + "&redirect_uri=https://client.example/cb&decision=allow&response_type=code"
	req := httptest.NewRequest("POST", "/oauth/authorize", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Location"))
}
