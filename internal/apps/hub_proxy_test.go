package apps

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// app.Test sends from 0.0.0.0 (not loopback), so it covers the "untrusted
// peer cannot spoof" side; the trusted side is checked through the config.
func TestTrustedProxy_HeaderIgnoredFromUntrustedPeer(t *testing.T) {
	cfg := fiber.Config{}
	trustProxy(&cfg)
	app := fiber.New(cfg)
	app.Get("/ip", func(c fiber.Ctx) error { return c.SendString(c.IP()) })

	req := httptest.NewRequest(fiber.MethodGet, "/ip", nil)
	req.Header.Set(proxyIPHeader, "203.0.113.7")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotEqual(t, "203.0.113.7", string(body))

	assert.True(t, cfg.TrustProxy)
	assert.True(t, cfg.TrustProxyConfig.Loopback)
	assert.Equal(t, "X-Real-IP", cfg.ProxyHeader)
}
