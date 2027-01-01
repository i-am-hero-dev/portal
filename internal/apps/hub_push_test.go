package apps

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

func TestServiceWorkerRoute(t *testing.T) {
	app := fiber.New()
	registerServiceWorker(app)
	resp, err := app.Test(httptest.NewRequest("GET", "/sw.js", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, resp.Header.Get("Content-Type"), "javascript")
	require.Equal(t, "/", resp.Header.Get("Service-Worker-Allowed"))
	require.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.True(t, strings.Contains(string(body), "addEventListener('push'"), "serves the worker")
}
