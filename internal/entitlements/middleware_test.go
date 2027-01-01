package entitlements_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// rateApp mimics the hub order: an "auth" middleware sets the tenant (and an
// actor when X-Token is sent), then the limiter, then the handlers.
func rateApp(t *testing.T, plan model.Plan, rl entitlements.RateLimiter) *fiber.App {
	t.Helper()
	svc, err := entitlements.New(entitlements.Config{
		Plans: entitlements.StaticPlan(plan), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		if tn := c.Get("X-Tenant"); tn != "" {
			ctx := tenant.Set(c.Context(), tn)
			if tok := c.Get("X-Token"); tok != "" {
				ctx = actor.Set(ctx, actor.Actor{ID: tok, Type: actor.TypeAgent})
			}
			c.SetContext(ctx)
		}
		return c.Next()
	})
	app.Use(entitlements.RateLimit(svc, rl, zap.NewNop()))
	ok := func(c fiber.Ctx) error { return c.SendString("ok") }
	app.Get("/tasks", ok)
	app.Post("/tasks", ok)
	app.Get("/api/v1/tasks", ok)
	app.Post("/mcp", ok)
	app.Get("/healthz", ok)
	app.Get("/static/app.js", ok)
	app.Post("/hooks/in/abc", ok)
	app.Post("/api/runner/v1/poll", ok)
	app.Post("/api/v1/agent-events", ok)
	return app
}

// answer is a response read and closed, so no test leaks a body.
type answer struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

func hit(t *testing.T, app *fiber.App, method, path string, hdr map[string]string, body string) answer {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test response
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return answer{StatusCode: resp.StatusCode, Header: resp.Header, Body: raw}
}

func TestRateLimit_Web429WithRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	rl := entitlements.NewMemoryRateLimiter(func() time.Time { return now })
	app := rateApp(t, model.PlanDemo, rl) // web 120 / min
	h := map[string]string{"X-Tenant": "u1"}

	for i := 0; i < 120; i++ {
		require.Equal(t, 200, hit(t, app, "GET", "/tasks", h, "").StatusCode, "request %d", i+1)
	}
	now = now.Add(20 * time.Second)
	resp := hit(t, app, "GET", "/tasks", h, "")
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Equal(t, "40", resp.Header.Get("Retry-After"), "the rest of the 60 s window")
	msg, err := url.QueryUnescape(resp.Header.Get("X-Error"))
	require.NoError(t, err)
	assert.Contains(t, msg, "allows 120 web requests a minute")
	assert.Contains(t, msg, "try again in 40 seconds")
	var body struct {
		Error struct{ Code, Message string }
	}
	require.NoError(t, json.Unmarshal(resp.Body, &body))
	assert.Equal(t, "RATE_LIMITED", body.Error.Code)
	assert.Equal(t, msg, body.Error.Message)

	// A new window lets the user in again.
	now = now.Add(41 * time.Second)
	assert.Equal(t, 200, hit(t, app, "GET", "/tasks", h, "").StatusCode)
}

func TestRateLimit_HTMXGetsErrorFragment(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil))
	h := map[string]string{"X-Tenant": "u1", "HX-Request": "true"}
	// A POST is counted with the pages, not with the page fragments.
	for i := 0; i < 120; i++ {
		hit(t, app, "POST", "/tasks", h, "")
	}
	resp := hit(t, app, "POST", "/tasks", h, "")
	assert.Equal(t, 429, resp.StatusCode)
	assert.Contains(t, string(resp.Body), `class="t-form-error"`)
}

func TestRateLimit_APIHasItsOwnBudget(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil)) // api 30 / min, web 120
	h := map[string]string{"X-Tenant": "u1"}
	for i := 0; i < 30; i++ {
		require.Equal(t, 200, hit(t, app, "GET", "/api/v1/tasks", h, "").StatusCode)
	}
	assert.Equal(t, 429, hit(t, app, "GET", "/api/v1/tasks", h, "").StatusCode)
	assert.Equal(t, 200, hit(t, app, "GET", "/tasks", h, "").StatusCode, "the web surface is a separate budget")
}

func TestRateLimit_PerActor(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil))
	agent := map[string]string{"X-Tenant": "u1", "X-Token": "tok1"}
	for i := 0; i < 30; i++ {
		hit(t, app, "GET", "/api/v1/tasks", agent, "")
	}
	assert.Equal(t, 429, hit(t, app, "GET", "/api/v1/tasks", agent, "").StatusCode)
	// The same tenant's browser (no token) and another token are not affected.
	assert.Equal(t, 200, hit(t, app, "GET", "/api/v1/tasks", map[string]string{"X-Tenant": "u1"}, "").StatusCode)
	assert.Equal(t, 200, hit(t, app, "GET", "/api/v1/tasks", map[string]string{"X-Tenant": "u1", "X-Token": "tok2"}, "").StatusCode)
}

func TestRateLimit_MCPGetsJSONRPCError(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil)) // mcp 10 / min
	h := map[string]string{"X-Tenant": "u1", "Content-Type": "application/json"}
	call := `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`
	for i := 0; i < 10; i++ {
		require.Equal(t, 200, hit(t, app, "POST", "/mcp", h, call).StatusCode)
	}
	resp := hit(t, app, "POST", "/mcp", h, call)
	assert.Equal(t, 429, resp.StatusCode)
	assert.NotEmpty(t, resp.Header.Get("Retry-After"))
	var rpc struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(resp.Body, &rpc))
	assert.Equal(t, "2.0", rpc.JSONRPC)
	assert.JSONEq(t, "7", string(rpc.ID), "the client can match the error to its request")
	assert.Contains(t, rpc.Error.Message, "allows 10 mcp requests a minute")
	assert.Equal(t, resp.Header.Get("X-Error"), url.QueryEscape(rpc.Error.Message))
}

func TestRateLimit_RunawayMCPTokenIsStoppedButNotWeb(t *testing.T) {
	app := rateApp(t, model.PlanOwner, entitlements.NewMemoryRateLimiter(nil))
	agent := map[string]string{"X-Tenant": "u1", "X-Token": "runaway", "Content-Type": "application/json"}
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for i := 0; i < 300; i++ {
		require.Equal(t, 200, hit(t, app, "POST", "/mcp", agent, call).StatusCode, "request %d", i+1)
	}
	resp := hit(t, app, "POST", "/mcp", agent, call)
	assert.Equal(t, 429, resp.StatusCode, "the runaway token is stopped after 300 (the simple level, no source registered)")
	assert.Contains(t, string(resp.Body), "allows 300 mcp requests a minute")

	// Another token and the owner's browser are not affected.
	other := map[string]string{"X-Tenant": "u1", "X-Token": "other", "Content-Type": "application/json"}
	assert.Equal(t, 200, hit(t, app, "POST", "/mcp", other, call).StatusCode)
	web := map[string]string{"X-Tenant": "u1"}
	for i := 0; i < 2000; i++ {
		require.Equal(t, 200, hit(t, app, "GET", "/tasks", web, "").StatusCode, "web is unlimited")
	}
}

func TestRateLimit_RunawayAPITokenIsStopped(t *testing.T) {
	app := rateApp(t, model.PlanOwner, entitlements.NewMemoryRateLimiter(nil))
	agent := map[string]string{"X-Tenant": "u1", "X-Token": "tok"}
	for i := 0; i < 300; i++ {
		require.Equal(t, 200, hit(t, app, "GET", "/api/v1/tasks", agent, "").StatusCode)
	}
	assert.Equal(t, 429, hit(t, app, "GET", "/api/v1/tasks", agent, "").StatusCode)
}

func TestRateLimit_RunnerAndHookIngestAreNotPlanLimited(t *testing.T) {
	app := rateApp(t, model.PlanOwner, entitlements.NewMemoryRateLimiter(nil))
	h := map[string]string{"X-Tenant": "u1", "X-Token": "hook"}
	for _, p := range []string{"/api/runner/v1/poll", "/api/v1/agent-events"} {
		for i := 0; i < 1000; i++ {
			require.Equal(t, 200, hit(t, app, "POST", p, h, "").StatusCode, "%s #%d", p, i+1)
		}
	}
}

func TestRateLimit_ExemptPathsAndAnonymous(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil))
	h := map[string]string{"X-Tenant": "u1"}
	for _, p := range []struct{ method, path string }{
		{"GET", "/healthz"}, {"GET", "/static/app.js"}, {"POST", "/hooks/in/abc"},
	} {
		for i := 0; i < 300; i++ {
			require.Equal(t, 200, hit(t, app, p.method, p.path, h, "").StatusCode, "%s %s", p.method, p.path)
		}
	}
	// No tenant (not signed in): not limited here.
	for i := 0; i < 300; i++ {
		require.Equal(t, 200, hit(t, app, "GET", "/tasks", nil, "").StatusCode)
	}
}

type brokenLimiter struct{}

func (brokenLimiter) Allow(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, io.ErrUnexpectedEOF
}

func TestRateLimit_LimiterOutageAllows(t *testing.T) {
	app := rateApp(t, model.PlanDemo, brokenLimiter{})
	assert.Equal(t, 200, hit(t, app, "GET", "/tasks", map[string]string{"X-Tenant": "u1"}, "").StatusCode)
}
