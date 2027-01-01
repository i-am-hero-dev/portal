package apps

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agenteventhandlers "iamhero.dev/internal/agentevent/handlers"
	agenteventmodel "iamhero.dev/internal/agentevent/model"

	"iamhero.dev/pkg/dockertool"
)

// The body limit of the app is raised to fit a page; capBodies must keep the
// old 6 MB for every other route.
func TestCapBodies(t *testing.T) {
	app := fiber.New(fiber.Config{BodyLimit: pagesBodyLimit})
	app.Use(capBodies)
	app.Post("/*", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	post := func(path string, n int) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("a", n)))
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode
	}
	assert.Equal(t, http.StatusOK, post("/attachments", defaultBodyLimit))
	assert.Equal(t, http.StatusRequestEntityTooLarge, post("/attachments", defaultBodyLimit+1))
	assert.Equal(t, http.StatusRequestEntityTooLarge, post("/uploads/token", 10<<20))
	assert.Equal(t, http.StatusOK, post("/page-uploads/token", 10<<20))
}

func TestCapBodies_TranscriptGzipUsesWireSize(t *testing.T) {
	app := fiber.New(fiber.Config{BodyLimit: pagesBodyLimit})
	app.Use(capBodies)
	app.Post("/*", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	_, err := gz.Write(bytes.Repeat([]byte{'x'}, defaultBodyLimit+1))
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	post := func(path string, body []byte, encoding string) int {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set(fiber.HeaderContentEncoding, encoding)
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode
	}

	path := agenteventhandlers.TranscriptUploadPath
	assert.Equal(t, http.StatusOK, post(path, compressed.Bytes(), "gzip"))
	assert.Equal(t, http.StatusOK, post(agenteventmodel.TranscriptDeltaPath, compressed.Bytes(), "gzip"))
	assert.Equal(t, http.StatusOK, post(strings.ToUpper(path)+"/", compressed.Bytes(), "gzip"))
	assert.Equal(t, http.StatusRequestEntityTooLarge, post("/uploads/token", compressed.Bytes(), "gzip"))
	oversized := make([]byte, defaultBodyLimit+1)
	assert.Equal(t, http.StatusRequestEntityTooLarge, post(path, oversized, "gzip"))
	assert.Equal(t, http.StatusRequestEntityTooLarge, post(path, oversized, ""))
}

func TestAllowPageFrames_AddsFrameSrcOnly(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeaders)
	app.Use(allowPageFrames("https://iamhero.page", ""))
	app.Get("/", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	csp := resp.Header.Get("Content-Security-Policy")
	assert.Contains(t, csp, "script-src 'self'")
	assert.Contains(t, csp, "frame-ancestors 'none'")
	assert.Contains(t, csp, "frame-src https://iamhero.page")
}

// With a public pages site of its own the hub frames it too (the full preview
// of a public page), and still nothing else.
func TestAllowPageFrames_NamesThePublicSiteWhenThereIsOne(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeaders)
	app.Use(allowPageFrames("https://iamhero.page", "https://iamhero.link"))
	app.Get("/", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "frame-src https://iamhero.page https://iamhero.link")
}
