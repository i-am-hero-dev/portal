package entitlements_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// tierMap is a TierSource by tenant; a tenant it lacks is an error when fail is set.
type tierMap struct {
	tiers map[string]model.RateTier
	fail  bool
}

func (m tierMap) RateTierOf(_ context.Context, id string) (model.RateTier, error) {
	if m.fail {
		return "", errors.New("mongo down")
	}
	return m.tiers[id], nil
}

func TestLimitFor(t *testing.T) {
	owner, free, demo := model.PlanOwner.Entitlements(), model.PlanFree.Entitlements(), model.PlanDemo.Entitlements()
	tests := []struct {
		name    string
		e       model.Entitlements
		surface string
		tier    model.RateTier
		want    int
	}{
		{"free mcp simple", free, "/mcp", model.RateSimple, 300},
		{"free mcp advanced", free, "/mcp", model.RateAdvanced, 1200},
		{"free api simple", free, "/api/v1/tasks", model.RateSimple, 300},
		{"owner api advanced", owner, "/api/v1/tasks", model.RateAdvanced, 1200},
		{"empty level is simple", owner, "/mcp", "", 300},
		{"unknown level is simple", owner, "/mcp", "turbo", 300},
		{"web follows the plan, free", free, "/tasks", model.RateAdvanced, 300},
		{"web follows the plan, owner", owner, "/tasks", model.RateAdvanced, model.Unlimited},
		{"demo keeps its own mcp limit", demo, "/mcp", model.RateAdvanced, 10},
		{"demo keeps its own api limit", demo, "/api/v1/tasks", model.RateAdvanced, 30},
		{"demo web unchanged", demo, "/tasks", model.RateAdvanced, 120},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, entitlements.LimitFor(tt.e, entitlements.SurfaceOfPath(tt.surface), tt.tier))
		})
	}
}

// tierApp is the hub order with a level source: tenant "simple-user" and
// "adv-user" differ only in level.
func tierApp(t *testing.T, plan model.Plan, src entitlements.TierSource, now time.Time) *fiber.App {
	t.Helper()
	svc, err := entitlements.New(entitlements.Config{
		Plans: entitlements.StaticPlan(plan), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	svc.SetRateTiers(src)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx := tenant.Set(c.Context(), c.Get("X-Tenant"))
		ctx = actor.Set(ctx, actor.Actor{ID: c.Get("X-Token"), Type: actor.TypeAgent})
		c.SetContext(ctx)
		return c.Next()
	})
	app.Use(entitlements.RateLimit(svc, entitlements.NewMemoryRateLimiter(func() time.Time { return now }), zap.NewNop()))
	app.Post("/mcp", func(c fiber.Ctx) error { return c.SendString("ok") })
	return app
}

func callMCP(t *testing.T, app *fiber.App, tenantID, token string, n int) (last int, firstRefused int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		a := hit(t, app, http.MethodPost, "/mcp", map[string]string{"X-Tenant": tenantID, "X-Token": token}, `{"jsonrpc":"2.0","id":1}`)
		last = a.StatusCode
		if a.StatusCode == http.StatusTooManyRequests && firstRefused == 0 {
			firstRefused = i
		}
	}
	return last, firstRefused
}

func TestRateLimit_SimpleTokenRefusedAt301(t *testing.T) {
	src := tierMap{tiers: map[string]model.RateTier{"u1": model.RateSimple}}
	app := tierApp(t, model.PlanFree, src, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	last, first := callMCP(t, app, "u1", "tok", 310)
	assert.Equal(t, http.StatusTooManyRequests, last)
	assert.Equal(t, 301, first, "300 pass, the 301st is refused")
}

func TestRateLimit_AdvancedTokenPasses1000(t *testing.T) {
	src := tierMap{tiers: map[string]model.RateTier{"u2": model.RateAdvanced}}
	app := tierApp(t, model.PlanOwner, src, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	last, first := callMCP(t, app, "u2", "tok", 1000)
	assert.Equal(t, http.StatusOK, last)
	assert.Zero(t, first)
	_, first = callMCP(t, app, "u2", "tok", 300)
	assert.Equal(t, 201, first, "the 1201st request in the minute is refused")
}

func TestRateLimit_LevelsAreCountedPerTokenAndNoSourceIsSimple(t *testing.T) {
	app := tierApp(t, model.PlanFree, tierMap{fail: true}, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	_, first := callMCP(t, app, "u3", "tok-a", 310)
	assert.Equal(t, 301, first, "a failed level lookup limits as simple, never faster")
	last, _ := callMCP(t, app, "u3", "tok-b", 1)
	assert.Equal(t, http.StatusOK, last, "another token of the same user has its own budget")
}

func TestRateLimit_DemoKeepsItsOwnLowerMCPLimit(t *testing.T) {
	src := tierMap{tiers: map[string]model.RateTier{"demo": model.RateAdvanced}}
	app := tierApp(t, model.PlanDemo, src, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	_, first := callMCP(t, app, "demo", "tok", 20)
	assert.Equal(t, 11, first)
}
