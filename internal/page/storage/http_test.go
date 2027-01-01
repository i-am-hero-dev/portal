//go:build integration

package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

const (
	testHubOrigin   = "https://iamhero.dev"
	testPagesOrigin = "https://iamhero.page"
	payloadHTML     = `<html><body><img src=x onerror=alert(1)><script>document.cookie</script></body></html>`
)

func errorApp() *fiber.App {
	return fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
}

// answersApp serves the answers routes for tenant A with a fixed key -> id map.
func answersApp(t *testing.T, s *bench, tasks map[string]bson.ObjectID) *fiber.App {
	t.Helper()
	app := errorApp()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(ctxFor("A"))
		return c.Next()
	})
	byKey := func(_ context.Context, key string) (bson.ObjectID, error) {
		if id, ok := tasks[key]; ok {
			return id, nil
		}
		return bson.ObjectID{}, errx.NotFound("task not found")
	}
	page.NewHandler(s.Service, func(context.Context, string) (string, error) { return "HERO-1", nil }, testPagesOrigin).
		WithTaskByKey(byKey).RegisterRoutes(app)
	return app
}

func call(t *testing.T, app *fiber.App, method, path, body string) (status int, out string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(b)
}

// reply is the part of a response the tests look at; the body is already read
// and closed.
type reply struct {
	StatusCode int
	Header     http.Header
}

func get(t *testing.T, app *fiber.App, host, path string, hdr map[string]string) (rep reply, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, http.NoBody)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return reply{StatusCode: resp.StatusCode, Header: resp.Header}, string(b)
}
