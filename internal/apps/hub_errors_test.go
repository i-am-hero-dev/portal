package apps

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/fiberzap"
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
			resp, err := app.Test(req, dockertool.RequestLimit)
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

	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/hooks/in/ihk_supersecret", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Equal(t, 1, logs.Len())
	assert.Equal(t, "/hooks/in/…", logs.All()[0].ContextMap()["path"])
}

// Every line the error handler writes (a 500, a 401, a 404) carries the
// trace_id of the request, and the request line has the same one.
func TestErrorHandler_LinesCarryTraceID(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	log := zap.New(core)
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(log)})
	app.Use(fiberzap.New(log, nil))
	app.Get("/boom", func(fiber.Ctx) error { return errx.Internal("db down") })
	app.Get("/denied", func(fiber.Ctx) error { return errx.Unauthorized("no") })

	for _, path := range []string{"/boom", "/denied", "/missing"} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		id := resp.Header.Get("X-Trace-Id")
		_ = resp.Body.Close()
		require.Len(t, id, 32, path)
		n := 0
		for _, e := range logs.TakeAll() {
			assert.Equal(t, id, e.ContextMap()["trace_id"], "%s: %s", path, e.Message)
			n++
		}
		assert.GreaterOrEqual(t, n, 2, path)
	}
}

// An error that names its form field says so in a header, also when it is wrapped.
func TestErrorHandler_NamesTheField(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(zap.NewNop())})
	app.Post("/field", func(fiber.Ctx) error {
		return fmt.Errorf("save: %w", errx.Validation("too late").On("deferUntil").Wrap(errors.New("defer 2027-06-01")))
	})
	app.Post("/form", func(fiber.Ctx) error { return errx.Validation("bad") })

	for path, field := range map[string]string{"/field": "deferUntil", "/form": ""} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("HX-Request", "true")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, path)
		assert.Equal(t, field, resp.Header.Get("X-Error-Field"), path)
		assert.NotEmpty(t, resp.Header.Get("X-Error"), path)
	}
}

// A planted secret in an error (validation errors echo client input) never
// reaches the log, while the route, status, trace id and error kind do.
func TestErrorHandler_ErrorTextNeverLogged(t *testing.T) {
	const secret = "ihk_PLANTEDSECRET0123456789 alice@example.com" //nolint:gosec // planted fake credential: the test proves it is never logged
	core, logs := observer.New(zap.DebugLevel)
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(zap.New(core))})
	app.Get("/boom", func(fiber.Ctx) error {
		return fmt.Errorf("save task DEMO-1: %w", errx.Internal(secret))
	})
	app.Get("/bad", func(fiber.Ctx) error { return errx.Validation("title " + secret) })
	app.Get("/plain", func(fiber.Ctx) error { return errors.New(secret) })

	for _, path := range []string{"/boom", "/bad", "/plain"} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		_ = resp.Body.Close()
	}
	require.GreaterOrEqual(t, logs.Len(), 3)
	for _, e := range logs.All() {
		assert.NotContains(t, fmt.Sprint(e.ContextMap()), "PLANTED")
		assert.NotContains(t, fmt.Sprint(e.ContextMap()), "alice")
		assert.Equal(t, "request error", e.Message)
		m := e.ContextMap()
		assert.NotEmpty(t, m["error_kind"])
		assert.NotEmpty(t, m["path"])
		assert.NotZero(t, m["status"])
	}
}
