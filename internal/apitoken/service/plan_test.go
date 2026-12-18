package service_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/tenant"
)

// limitedSvc is a token service whose Create obeys plan; it counts active
// tokens the way the hub does.
func limitedSvc(t *testing.T, plan model.Plan) *service.Service {
	t.Helper()
	svc, _ := newSvc(t)
	ents, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(plan), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	ents.SetCounter(entitlements.ResourceAPITokens, func(ctx context.Context) (int64, error) {
		list, err := svc.List(ctx)
		return int64(len(list)), err
	})
	svc.SetEntitlements(ents)
	return svc
}

// Plans (HERO-260): demo has no API tokens, free caps how many are active,
// owner and an unwired service are unlimited, and the hub's own per-turn
// tokens are not counted.
func TestCreate_PlanLimits(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	in := func(name string) *apitoken.CreateInput {
		return &apitoken.CreateInput{Name: name, Scopes: []string{"tasks:read"}}
	}

	t.Run("demo cannot create tokens", func(t *testing.T) {
		_, _, err := limitedSvc(t, model.PlanDemo).Create(ctx, in("laptop"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not include API tokens and MCP keys")
	})
	t.Run("free allows ten active tokens, then refuses", func(t *testing.T) {
		svc := limitedSvc(t, model.PlanFree)
		for i := 0; i < 10; i++ {
			_, _, err := svc.Create(ctx, in("t"+strconv.Itoa(i)))
			require.NoError(t, err, "token %d", i+1)
		}
		_, _, err := svc.Create(ctx, in("eleventh"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "your free plan allows 10 API tokens")
		_, _, err = svc.Create(ctx, &apitoken.CreateInput{Name: "Assistant", Scopes: []string{"tasks:write"}, System: true})
		require.NoError(t, err, "the hub's own per-turn token is not capped by the plan")
	})
	t.Run("owner is unlimited", func(t *testing.T) {
		svc := limitedSvc(t, model.PlanOwner)
		for i := 0; i < 30; i++ {
			_, _, err := svc.Create(ctx, in("t"+strconv.Itoa(i)))
			require.NoError(t, err)
		}
	})
	t.Run("a service without plans is unlimited", func(t *testing.T) {
		svc, _ := newSvc(t)
		_, _, err := svc.Create(ctx, in("x"))
		require.NoError(t, err)
	})
}
