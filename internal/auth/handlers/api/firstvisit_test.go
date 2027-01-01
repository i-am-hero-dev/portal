package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// The first page view stores the referrer and utm in a cookie; at sign-in
// the cookie, the IP and Cloudflare's country become the signup record.
func TestFirstVisit_SourceReachesTheSignup(t *testing.T) {
	app := fiber.New()
	app.Use(FirstVisit("iamhero.dev", true))
	app.Get("/", func(c fiber.Ctx) error { return c.SendString("home") })
	app.Get("/signin", func(c fiber.Ctx) error {
		s := signupFromRequest(c)
		require.Equal(t, "https://news.example.com/post", s.Referrer)
		require.Equal(t, "x", s.UTMSource)
		require.Equal(t, "/", s.Landing)
		require.Equal(t, "UA", s.Country)
		return c.SendString("ok")
	})

	req := httptest.NewRequest(http.MethodGet, "/?utm_source=x", nil)
	req.Header.Set("Referer", "https://news.example.com/post")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	_ = resp.Body.Close()
	cookies := resp.Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, FirstVisitCookie, cookies[0].Name)
	require.True(t, cookies[0].HttpOnly)
	require.True(t, cookies[0].Secure, "the site is https even when nginx speaks http to the hub")

	// A later visit with another source keeps the first one.
	again := httptest.NewRequest(http.MethodGet, "/?utm_source=y", nil)
	again.AddCookie(cookies[0])
	resp, err = app.Test(again, dockertool.RequestLimit)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Empty(t, resp.Cookies(), "the first source wins")

	in := httptest.NewRequest(http.MethodGet, "/signin", nil)
	in.AddCookie(cookies[0])
	in.Header.Set("CF-IPCountry", "UA")
	resp, err = app.Test(in, dockertool.RequestLimit)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

// A referrer from iamhero itself is navigation, not a source; htmx
// fragments and assets never set the cookie.
func TestFirstVisit_SkipsOwnHostFragmentsAndAssets(t *testing.T) {
	app := fiber.New()
	app.Use(FirstVisit("iamhero.dev", true))
	app.Get("/*", func(c fiber.Ctx) error { return c.SendString("x") })

	for _, tc := range []struct {
		path, hx string
		set      bool
	}{{"/static/app.js", "", false}, {"/tasks", "true", false}, {"/tasks", "", true}} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Referer", "https://iamhero.dev/inbox")
		if tc.hx != "" {
			req.Header.Set("HX-Request", tc.hx)
		}
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Equal(t, tc.set, len(resp.Cookies()) == 1, tc.path)
		if tc.set {
			require.NotContains(t, resp.Cookies()[0].Value, "ref=", "own host is not a referrer")
		}
	}
}
