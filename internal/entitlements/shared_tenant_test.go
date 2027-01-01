package entitlements_test

import (
	"context"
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

// plansOf is a PlanSource by id; an id it lacks is on free.
type plansOf map[string]model.Plan

func (p plansOf) PlanOf(_ context.Context, id string) (model.Plan, error) {
	if plan, ok := p[id]; ok {
		return plan, nil
	}
	return model.PlanFree, nil
}

// Payer: "team" and "family" are alice's, any other tenant is its own.
func (p plansOf) Payer(_ context.Context, id string) (userID string, tenantIDs []string, err error) {
	if id == "team" || id == "family" || id == "alice" {
		return "alice", []string{"alice", "team", "family"}, nil
	}
	return id, []string{id}, nil
}

func in(tenantID, person string) context.Context {
	return actor.WithOwner(tenant.Set(context.Background(), tenantID), person)
}

// "team" is on its owner's demo plan, bob on free: demo has no keys, webhooks
// or runners, free has all of them.
func sharedSvc(t *testing.T) *entitlements.Service {
	t.Helper()
	svc, err := entitlements.New(entitlements.Config{
		Plans: plansOf{"team": model.PlanDemo}, Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	none := func(context.Context) (int64, error) { return 0, nil }
	svc.SetCounter(entitlements.ResourceAPITokens, none)
	svc.SetCounter(entitlements.ResourceRunners, none)
	noneIn := func(context.Context, []string) (int64, error) { return 0, nil }
	svc.SetTenantsCounter(entitlements.ResourceWebhooks, noneIn)
	svc.SetStorageUsed(noneIn)
	return svc
}

// What is one person's follows their own plan; what is shared, the tenant's.
func TestSharedTenant_PersonalThingsFollowThePersonsPlan(t *testing.T) {
	svc, bob := sharedSvc(t), in("team", "bob")
	require.NoError(t, svc.Require(bob, entitlements.FeatureAPITokens))
	require.NoError(t, svc.Require(bob, entitlements.FeaturePush))
	require.NoError(t, svc.CheckCount(bob, entitlements.ResourceAPITokens))
	require.NoError(t, svc.CheckCount(bob, entitlements.ResourceRunners))
	requireRefused(t, svc.CheckCount(bob, entitlements.ResourceWebhooks), "this tenant's demo plan")
	svc.SetCounter(entitlements.ResourceRunners, func(context.Context) (int64, error) { return 3, nil })
	requireRefused(t, svc.CheckCount(bob, entitlements.ResourceRunners), "your free plan allows 3 runners in all your tenants")
	requireRefused(t, svc.CheckCount(in("bob", "bob"), entitlements.ResourceRunners), "your free plan allows 3 runners: remove")

	u, err := svc.Usage(bob)
	require.NoError(t, err)
	free, demo := model.PlanFree.Entitlements(), model.PlanDemo.Entitlements()
	assert.Equal(t, model.PlanDemo, u.Plan)
	assert.Equal(t, model.PlanFree, u.OwnPlan)
	assert.Equal(t, free.MaxAPITokens, u.Entitlements.MaxAPITokens)
	assert.Equal(t, demo.MaxWebhooks, u.Entitlements.MaxWebhooks)
	assert.Equal(t, demo.MaxStorageMB, u.Entitlements.MaxStorageMB)

	u, err = svc.Usage(in("bob", "bob"))
	require.NoError(t, err)
	assert.Empty(t, u.OwnPlan, "a personal tenant has one plan")
}

// A day's AI calls are one budget in every tenant the person works in, and
// another member's use does not touch it; production checks are the tenant's.
func TestSharedTenant_DailyQuotasAreCountedPerPerson(t *testing.T) {
	svc := sharedSvc(t)
	limit := model.PlanFree.Entitlements().MaxLLMCallsPerDay
	require.Positive(t, limit)
	for i := range limit {
		where := []string{"team", "bob"}[i%2]
		require.NoError(t, svc.Spend(in(where, "bob"), entitlements.QuotaLLMCalls))
	}
	requireRefused(t, svc.Spend(in("team", "bob"), entitlements.QuotaLLMCalls), "your free plan")
	require.NoError(t, svc.Spend(in("team", "carol"), entitlements.QuotaLLMCalls))

	u, err := svc.Usage(in("team", "bob"))
	require.NoError(t, err)
	assert.EqualValues(t, limit, u.LLMCallsToday)
}

// Requests are limited by the person's plan with one budget in all tenants:
// switching the tenant gives no new one.
func TestSharedTenant_RateLimitIsThePersons(t *testing.T) {
	svc := sharedSvc(t)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		who := c.Get("X-Person")
		c.SetContext(actor.WithPerson(actor.Set(tenant.Set(c.Context(), c.Get("X-Tenant")), actor.Actor{ID: who, Type: actor.TypeUser}), who))
		return c.Next()
	})
	now := time.Now()
	app.Use(entitlements.RateLimit(svc, entitlements.NewMemoryRateLimiter(func() time.Time { return now }), zap.NewNop()))
	app.Get("/tasks", func(c fiber.Ctx) error { return c.SendString("ok") })
	get := func(tenantID, who string) int {
		return hit(t, app, "GET", "/tasks", map[string]string{"X-Tenant": tenantID, "X-Person": who}, "").StatusCode
	}
	limit := model.PlanFree.Entitlements().WebRPM
	for range limit {
		require.Equal(t, 200, get("team", "bob"))
	}
	assert.Equal(t, 429, get("team", "bob"))
	assert.Equal(t, 429, get("bob", "bob"), "the same person in another tenant")
	assert.Equal(t, 200, get("team", "carol"))
}
