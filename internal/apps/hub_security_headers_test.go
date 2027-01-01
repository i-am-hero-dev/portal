package apps

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

func TestSecurityHeaders_SetAndOverridable(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeaders)
	app.Get("/page", func(c fiber.Ctx) error { return c.SendString("x") })
	app.Get("/download", func(c fiber.Ctx) error {
		c.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		return c.SendString("x")
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/page", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test response
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", resp.Header.Get("X-Frame-Options"))
	assert.Equal(t, "strict-origin-when-cross-origin", resp.Header.Get("Referrer-Policy"))
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'")

	resp, err = app.Test(httptest.NewRequest("GET", "/download", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test response
	assert.Equal(t, "default-src 'none'; sandbox", resp.Header.Get("Content-Security-Policy"))
}
