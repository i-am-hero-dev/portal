package public

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

func get(t *testing.T, app *fiber.App, path string) (status int, contentType, cacheControl, body string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(fiber.MethodGet, path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"), string(raw)
}

func TestLLM_PublicMarkdownWithConnectAndGuide(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, "https://example.test/", "## basics\nGUIDE-MARKER\n")

	code, ct, cache, body := get(t, app, "/llm.md")
	assert.Equal(t, 200, code)
	assert.Equal(t, "text/markdown; charset=utf-8", ct)
	assert.Equal(t, "public, max-age=3600", cache)
	assert.Contains(t, body, "https://example.test/mcp")
	assert.NotContains(t, body, "{{BASE}}")
	assert.Contains(t, body, "claude mcp add --transport http iamhero https://example.test/mcp")
	assert.Contains(t, body, "[mcp_servers.iamhero]")
	assert.Contains(t, body, "GUIDE-MARKER", "the guide is appended verbatim")
}

func TestLLMSTxt_PointsAtLLMMd(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, "https://example.test", "g")
	code, _, _, body := get(t, app, "/llms.txt")
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "https://example.test/llm.md")
}
