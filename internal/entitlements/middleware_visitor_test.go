package entitlements_test

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/tenant"
)

// TestRateLimit_VisitorKeyGivesEachVisitorABudget: the demo account is one
// user for everybody, so the limiter must count by the visitor's session, not
// by the user (HERO-259).
func TestRateLimit_VisitorKeyGivesEachVisitorABudget(t *testing.T) {
	svc, err := entitlements.New(entitlements.Config{
		Plans: entitlements.StaticPlan(model.PlanDemo), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { // the shared user, always the same tenant
		c.SetContext(tenant.Set(c.Context(), "demo-user"))
		return c.Next()
	})
	app.Use(entitlements.RateLimit(svc, entitlements.NewMemoryRateLimiter(nil), zap.NewNop(),
		entitlements.WithVisitorKey(func(context.Context) string { return "" }), // a nil-ish key falls back to the actor
	))
	app.Get("/tasks", func(c fiber.Ctx) error { return c.SendString("ok") })

	// Without a visitor key everybody shares the 120/min budget...
	for i := 0; i < 120; i++ {
		require.Equal(t, 200, hit(t, app, "GET", "/tasks", nil, "").StatusCode)
	}
	assert.Equal(t, 429, hit(t, app, "GET", "/tasks", nil, "").StatusCode)

	// ...with one, a second visitor still gets in after the first used up theirs.
	visitor := "a"
	app2 := fiber.New()
	app2.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "demo-user"))
		return c.Next()
	})
	app2.Use(entitlements.RateLimit(svc, entitlements.NewMemoryRateLimiter(nil), zap.NewNop(),
		entitlements.WithVisitorKey(func(context.Context) string { return visitor }),
	))
	app2.Get("/tasks", func(c fiber.Ctx) error { return c.SendString("ok") })
	for i := 0; i < 120; i++ {
		require.Equal(t, 200, hit(t, app2, "GET", "/tasks", nil, "").StatusCode)
	}
	assert.Equal(t, 429, hit(t, app2, "GET", "/tasks", nil, "").StatusCode, "visitor a is out of budget")
	visitor = "b"
	assert.Equal(t, 200, hit(t, app2, "GET", "/tasks", nil, "").StatusCode, "visitor b has their own")
}
