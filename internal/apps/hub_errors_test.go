package apps

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/errx"
)

// A signed-out browser goes to /login; API clients and token requests
// still get a 401.
func TestErrorHandler_UnauthorizedRedirectsBrowsersToLogin(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(zap.NewNop())})
	app.Get("/today", func(fiber.Ctx) error { return errx.Unauthorized("authentication required") })
	app.Post("/inbox", func(fiber.Ctx) error { return errx.Unauthorized("authentication required") })

	cases := []struct {
		name       string
		method     string
		path       string
		headers    map[string]string
		wantStatus int
		wantHeader [2]string
	}{
		{"page load", http.MethodGet, "/today", map[string]string{"Accept": "text/html"}, http.StatusSeeOther, [2]string{"Location", "/login"}},
		{"htmx", http.MethodPost, "/inbox", map[string]string{"HX-Request": "true"}, http.StatusUnauthorized, [2]string{"HX-Redirect", "/login"}},
		{"json api", http.MethodGet, "/today", map[string]string{"Accept": "application/json"}, http.StatusUnauthorized, [2]string{}},
		{"bad token", http.MethodGet, "/today", map[string]string{"Accept": "text/html", "Authorization": "Bearer x"}, http.StatusUnauthorized, [2]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			resp, err := app.Test(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			if tc.wantHeader[0] != "" {
				assert.Equal(t, tc.wantHeader[1], resp.Header.Get(tc.wantHeader[0]))
				if tc.wantStatus != http.StatusUnauthorized {
					assert.Contains(t, []int{http.StatusFound, http.StatusSeeOther}, resp.StatusCode)
					return
				}
			}
			assert.Equal(t, tc.wantStatus, resp.StatusCode)
		})
	}
}

// The error handler logs the path; a webhook token in it must not reach the log.
func TestErrorHandler_RedactsTokenPaths(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(zap.New(core))})
	app.Post("/hooks/in/:token", func(fiber.Ctx) error { return errx.Unauthorized("bad") })

	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/hooks/in/ihk_supersecret", nil))
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Equal(t, 1, logs.Len())
	assert.Equal(t, "/hooks/in/…", logs.All()[0].ContextMap()["path"])
}
