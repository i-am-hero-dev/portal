package publiclimit

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
)

func newApp(rules []Rule) *fiber.App {
	app := fiber.New()
	app.Use(New(entitlements.NewMemoryRateLimiter(nil), zap.NewNop(), rules))
	app.All("/*", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	return app
}

// post sends a form POST and returns the status and the Retry-After header;
// the body is closed here so callers never leak it.
func post(t *testing.T, app *fiber.App, path, body string) (status int, retryAfter string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	return resp.StatusCode, resp.Header.Get("Retry-After")
}

func code(t *testing.T, app *fiber.App, path, body string) int {
	t.Helper()
	st, _ := post(t, app, path, body)
	return st
}

func TestRules_LimitPerIP(t *testing.T) {
	rules := DefaultRules()
	app := newApp(rules)
	for i := 0; i < 10; i++ {
		require.Equal(t, 200, code(t, app, "/oauth/register", ""))
	}
	st, retry := post(t, app, "/oauth/register", "")
	assert.Equal(t, 429, st)
	assert.NotEmpty(t, retry)
	// Another group is unaffected.
	assert.Equal(t, 200, code(t, app, "/oauth/token", ""))
}

func TestRules_MagicLinkPerEmail(t *testing.T) {
	app := newApp(DefaultRules())
	form := url.Values{"email": {"Victim@Example.com"}}.Encode()
	for i := 0; i < 5; i++ {
		require.Equal(t, 200, code(t, app, "/auth/magic-link", form))
	}
	assert.Equal(t, 429, code(t, app, "/auth/magic-link", form), "6th mail to one address")
	other := url.Values{"email": {"other@example.com"}}.Encode()
	assert.Equal(t, 200, code(t, app, "/auth/magic-link", other))
}

func TestRules_PerHook(t *testing.T) {
	app := newApp(DefaultRules())
	for i := 0; i < 60; i++ {
		require.Equal(t, 200, code(t, app, "/hooks/in/ihk_a", ""))
	}
	assert.Equal(t, 429, code(t, app, "/hooks/in/ihk_a", ""))
	assert.Equal(t, 200, code(t, app, "/hooks/in/ihk_b", ""))
}

func TestIsOAuthStart(t *testing.T) {
	assert.True(t, isOAuthStart("GET", "/auth/github"))
	assert.True(t, isOAuthStart("GET", "/auth/google/callback"))
	for _, p := range []string{"/auth/logout", "/auth/profile", "/auth/device/x", "/auth/magic-link", "/login", "/auth/"} {
		assert.False(t, isOAuthStart("GET", p), p)
	}
}

// HERO-265 review: Fiber routes /OAuth/register/ to the same handler, so the
// limit counts every spelling of the path as the same route.
func TestRules_MixedCaseAndTrailingSlashCountTheSame(t *testing.T) {
	app := newApp(DefaultRules())
	spellings := []string{"/oauth/register", "/OAuth/register", "/oauth/register/", "/OAUTH//register", "/oauth/./register"}
	for i := 0; i < 10; i++ {
		require.Equal(t, 200, code(t, app, spellings[i%len(spellings)], ""))
	}
	for _, p := range spellings {
		assert.Equal(t, 429, code(t, app, p, ""), p)
	}
	// One hook in any case of the prefix is one hook; its token keeps its case.
	for i := 0; i < 60; i++ {
		p := "/hooks/in/ihk_Ab"
		if i%2 == 1 {
			p = "/Hooks/IN/ihk_Ab/"
		}
		require.Equal(t, 200, code(t, app, p, ""))
	}
	assert.Equal(t, 429, code(t, app, "/HOOKS/in/ihk_Ab", ""))
	assert.Equal(t, "ihk_Ab", hookToken("/Hooks/In/ihk_Ab/"))
}
