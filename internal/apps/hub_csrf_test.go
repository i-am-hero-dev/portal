package apps

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// TestSameOriginWrites: a cookie-carrying write from another origin or site
// is refused; same-origin, no-cookie, bearer and safe requests pass (HERO-360).
func TestSameOriginWrites(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	app.Use(sameOriginWrites("https://iamhero.dev"))
	app.All("/auth/:provider/callback", func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })
	app.All("/x", func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

	cases := map[string]struct {
		method string
		hdr    map[string]string
		want   int
	}{
		"same-origin fetch":      {"POST", map[string]string{"Cookie": "s=1", "Sec-Fetch-Site": "same-origin"}, 204},
		"typed address":          {"POST", map[string]string{"Cookie": "s=1", "Sec-Fetch-Site": "none"}, 204},
		"sibling subdomain":      {"POST", map[string]string{"Cookie": "s=1", "Sec-Fetch-Site": "same-site"}, 403},
		"cross-site":             {"POST", map[string]string{"Cookie": "s=1", "Sec-Fetch-Site": "cross-site"}, 403},
		"origin matches":         {"DELETE", map[string]string{"Cookie": "s=1", "Origin": "https://iamhero.dev"}, 204},
		"origin differs":         {"PUT", map[string]string{"Cookie": "s=1", "Origin": "https://evil.iamhero.dev"}, 403},
		"origin null":            {"POST", map[string]string{"Cookie": "s=1", "Origin": "null"}, 403},
		"no browser headers":     {"POST", map[string]string{"Cookie": "s=1"}, 204},
		"no cookie, cross-site":  {"POST", map[string]string{"Sec-Fetch-Site": "cross-site"}, 204},
		"bearer, cross-site":     {"POST", map[string]string{"Cookie": "s=1", "Authorization": "Bearer x", "Sec-Fetch-Site": "cross-site"}, 204},
		"safe method cross-site": {"GET", map[string]string{"Cookie": "s=1", "Sec-Fetch-Site": "cross-site"}, 204},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/x", nil)
			for k, v := range tc.hdr {
				req.Header.Set(k, v)
			}
			resp, err := app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, tc.want, resp.StatusCode)
		})
	}
}

// TestSameOriginWrites_AppleFormPost: Apple's sign-in callback is a cross-site
// form POST with the oauth_state cookie and must pass; other cross-site
// cookie writes stay refused (HERO-360 review).
func TestSameOriginWrites_AppleFormPost(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	app.Use(sameOriginWrites("https://iamhero.dev"))
	app.All("/*", func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

	for p, want := range map[string]int{
		"/auth/apple/callback":     204,
		"/auth/apple/callback/":    204,
		"/auth/x/callback/extra":   403,
		"/auth/callback":           403,
		"/settings/tokens":         403,
		"/api/auth/apple/callback": 403,
	} {
		req := httptest.NewRequest("POST", p, nil)
		req.Header.Set("Cookie", "oauth_state=abc")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://appleid.apple.com")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, want, resp.StatusCode, p)
	}
}
