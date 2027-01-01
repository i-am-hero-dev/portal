package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

func TestAfterLoginPath(t *testing.T) {
	good := "/approve?l=0123456789abcdef0123456789abcdef"
	invite := "/invite?t=" + strings.Repeat("0a", 32)
	cases := map[string]string{
		invite:                         invite,
		invite + "&x=1":                "/today",
		"/invite?t=short":              "/today",
		good:                           good,
		"/oauth/authorize?client_id=x": "/oauth/authorize?client_id=x",
		"/approve?l=short":             "/today",
		"/approve?l=0123456789abcdef0123456789abcdef&x=https://evil.example": "/today",
		"https://evil.example/": "/today",
		"//evil.example":        "/today",
		"":                      "/today",
	}
	for cookie, want := range cases {
		app := fiber.New()
		app.Get("/", func(c fiber.Ctx) error { return c.SendString(AfterLoginPath(c)) })
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: AfterLoginCookie, Value: cookie}) //nolint:gosec // request cookie in a test
		}
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		buf := make([]byte, 200)
		n, _ := resp.Body.Read(buf)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, want, string(buf[:n]), cookie)
	}
}
