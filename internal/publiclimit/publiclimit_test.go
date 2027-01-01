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
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// newApp wires both stages like the hub: the early middleware, a stand-in
// for the auth middlewares (header X-Test-User = signed-in user), the late
// middleware. opts reach both.
func newApp(rules []Rule, opts ...Option) *fiber.App {
	app := fiber.New()
	l := entitlements.NewMemoryRateLimiter(nil)
	app.Use(NewEarly(l, zap.NewNop(), rules, opts...))
	app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			c.SetContext(tenant.Set(c.Context(), u))
		}
		return c.Next()
	})
	app.Use(NewLate(l, zap.NewNop(), rules, opts...))
	app.All("/*", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	return app
}

// post sends a form POST and returns the status and the Retry-After header;
// the body is closed here so callers never leak it.
func post(t *testing.T, app *fiber.App, path, body string) (status int, retryAfter string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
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
	rules := DefaultRules(budget)
	app := newApp(rules)
	for i := 0; i < 30; i++ {
		require.Equal(t, 200, code(t, app, "/oauth/register", ""))
	}
	st, retry := post(t, app, "/oauth/register", "")
	assert.Equal(t, 429, st)
	assert.NotEmpty(t, retry)
	// Another group is unaffected.
	assert.Equal(t, 200, code(t, app, "/oauth/token", ""))
}

func TestRules_MagicLinkPerEmail(t *testing.T) {
	app := newApp(DefaultRules(budget))
	form := url.Values{"email": {"Victim@Example.com"}}.Encode()
	for i := 0; i < 5; i++ {
		require.Equal(t, 200, code(t, app, "/auth/magic-link", form))
	}
	assert.Equal(t, 429, code(t, app, "/auth/magic-link", form), "6th mail to one address")
	other := url.Values{"email": {"other@example.com"}}.Encode()
	assert.Equal(t, 200, code(t, app, "/auth/magic-link", other))
}

func TestRules_PerHook(t *testing.T) {
	app := newApp(DefaultRules(budget))
	for i := 0; i < 120; i++ {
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

// Fiber routes /OAuth/register/ to the same handler, so the
// limit counts every spelling of the path as the same route.
func TestRules_MixedCaseAndTrailingSlashCountTheSame(t *testing.T) {
	app := newApp(DefaultRules(budget))
	spellings := []string{"/oauth/register", "/OAuth/register", "/oauth/register/", "/OAUTH//register", "/oauth/./register"}
	for i := 0; i < 30; i++ {
		require.Equal(t, 200, code(t, app, spellings[i%len(spellings)], ""))
	}
	for _, p := range spellings {
		assert.Equal(t, 429, code(t, app, p, ""), p)
	}
	// One hook in any case of the prefix is one hook; its token keeps its case.
	for i := 0; i < 120; i++ {
		p := "/hooks/in/ihk_Ab"
		if i%2 == 1 {
			p = "/Hooks/IN/ihk_Ab/"
		}
		require.Equal(t, 200, code(t, app, p, ""))
	}
	assert.Equal(t, 429, code(t, app, "/HOOKS/in/ihk_Ab", ""))
	assert.Equal(t, "ihk_Ab", hookToken("/Hooks/In/ihk_Ab/"))
}

// A double slash must not hide the token from the per-hook counter.
func TestHookToken_NonCanonicalPaths(t *testing.T) {
	for _, p := range []string{"/hooks//in/ihk_Ab", "/hooks/./in/ihk_Ab", "//hooks/in//ihk_Ab/", "/x/../hooks/in/ihk_Ab"} {
		assert.Equal(t, "ihk_Ab", hookToken(p), p)
	}
}

// Routes with a token lookup or a big body are limited per IP (loosely) and,
// when they carry a credential, per credential (tightly).
func TestRules_TokenRoutesLimited(t *testing.T) {
	cases := []struct {
		path  string
		limit int
	}{
		{"/api/vaults/enroll", 30}, {"/auth/magic-link/verify", 60}, {"/api/runner/pair", 60},
		// Per credential: the path token of a link.
		{"/uploads/tok", 60}, {"/downloads/tok", 120},
	}
	for _, tc := range cases {
		app := newApp(DefaultRules(budget))
		for i := 0; i < tc.limit; i++ {
			require.Equal(t, 200, code(t, app, tc.path, ""), tc.path)
		}
		assert.Equal(t, 429, code(t, app, tc.path, ""), tc.path)
	}
}

func TestRules_MCPRefusedBeforeAuth(t *testing.T) {
	app := newApp(DefaultRules(budget))
	// Bad tokens: the stand-in auth never runs for a refused request.
	hit := func() int {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer bad")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { require.NoError(t, resp.Body.Close()) }()
		return resp.StatusCode
	}
	for i := 0; i < 1200; i++ {
		require.Equal(t, 200, hit(), "request %d", i+1)
	}
	assert.Equal(t, http.StatusTooManyRequests, hit())
	// Other paths and the well-known metadata are not in this bucket.
	assert.Equal(t, 200, code(t, app, "/.well-known/oauth-protected-resource/mcp", ""))
}

func TestRules_AgentEventsPerToken(t *testing.T) {
	app := newApp(DefaultRules(budget))
	for i := 0; i < 700; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agent-events", strings.NewReader("{}"))
		req.Header.Set("X-Test-User", "u1")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, 200, resp.StatusCode, "a signed-in hook gets the 3000 bucket, request %d", i+1)
	}
}
