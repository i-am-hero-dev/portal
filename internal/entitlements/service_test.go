package entitlements_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// newSvc builds a service on one fixed plan; counts reports what the tenant
// holds of each resource.
func newSvc(t *testing.T, plan model.Plan, counts map[entitlements.Resource]int64, storageBytes int64) *entitlements.Service {
	t.Helper()
	svc, err := entitlements.New(entitlements.Config{
		Plans: entitlements.StaticPlan(plan), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	for r, n := range counts {
		if r == entitlements.ResourceWebhooks {
			svc.SetTenantsCounter(r, func(context.Context, []string) (int64, error) { return n, nil })
			continue
		}
		svc.SetCounter(r, func(context.Context) (int64, error) { return n, nil })
	}
	svc.SetStorageUsed(func(context.Context, []string) (int64, error) { return storageBytes, nil })
	return svc
}

func ctxOf(id string) context.Context { return tenant.Set(context.Background(), id) }

func requireRefused(t *testing.T, err error, contains string) {
	t.Helper()
	require.Error(t, err)
	var e *errx.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, errx.KindForbidden, e.Kind())
	assert.Contains(t, err.Error(), contains)
}

func TestNew_RequiresDependencies(t *testing.T) {
	_, err := entitlements.New(entitlements.Config{})
	require.Error(t, err)
}

func TestService_Entitlements_ReturnsPlanLimits(t *testing.T) {
	for _, p := range []model.Plan{model.PlanOwner, model.PlanFree, model.PlanDemo} {
		got, err := newSvc(t, p, nil, 0).Entitlements(context.Background(), "t1")
		require.NoError(t, err)
		assert.Equal(t, p.Entitlements(), got, string(p))
	}
}

type countingPlans struct {
	entitlements.StaticPlan
	calls int
	plan  model.Plan
}

func (c *countingPlans) PlanOf(context.Context, string) (model.Plan, error) {
	c.calls++
	return c.plan, nil
}

func TestService_Lookup_CachesUntilTTLOrInvalidate(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &countingPlans{plan: model.PlanFree}
	svc, err := entitlements.New(entitlements.Config{
		Plans: src, Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(), CacheTTL: time.Minute,
	}, entitlements.WithClock(func() time.Time { return now }))
	require.NoError(t, err)
	ctx := context.Background()

	_, err = svc.Lookup(ctx, "t1")
	require.NoError(t, err)
	_, err = svc.Lookup(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, 1, src.calls, "second lookup is served from the cache")

	now = now.Add(61 * time.Second)
	_, err = svc.Lookup(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, 2, src.calls, "expired entry is read again")

	svc.Invalidate("t1")
	src.plan = model.PlanDemo
	acc, err := svc.Lookup(ctx, "t1")
	require.NoError(t, err)
	assert.Equal(t, 3, src.calls)
	assert.Equal(t, model.PlanDemo, acc.Plan, "a plan change shows at once after Invalidate")
}

type failingPlans struct{ entitlements.StaticPlan }

func (failingPlans) PlanOf(context.Context, string) (model.Plan, error) {
	return "", errors.New("mongo down")
}

func TestService_PlanLookupError_IsReturned(t *testing.T) {
	svc, err := entitlements.New(entitlements.Config{Plans: failingPlans{}, Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	assert.Error(t, svc.Require(ctxOf("t1"), entitlements.FeaturePush))
}

// Enforcement per creation point: what each plan allows and refuses.
func TestService_Require(t *testing.T) {
	tests := []struct {
		name    string
		plan    model.Plan
		feature entitlements.Feature
		refused string
	}{
		{"owner may create API tokens", model.PlanOwner, entitlements.FeatureAPITokens, ""},
		{"free may create API tokens", model.PlanFree, entitlements.FeatureAPITokens, ""},
		{"demo has no API tokens or MCP keys", model.PlanDemo, entitlements.FeatureAPITokens, "does not include API tokens and MCP keys"},
		{"owner may subscribe to push", model.PlanOwner, entitlements.FeaturePush, ""},
		{"free may subscribe to push", model.PlanFree, entitlements.FeaturePush, ""},
		{"demo has no push", model.PlanDemo, entitlements.FeaturePush, "does not include push notifications"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newSvc(t, tt.plan, nil, 0).Require(ctxOf("t1"), tt.feature)
			if tt.refused == "" {
				require.NoError(t, err)
				return
			}
			requireRefused(t, err, tt.refused)
		})
	}
}

func TestService_CheckCount(t *testing.T) {
	tests := []struct {
		name     string
		plan     model.Plan
		resource entitlements.Resource
		held     int64
		refused  string
	}{
		{"owner has unlimited runners", model.PlanOwner, entitlements.ResourceRunners, 500, ""},
		{"free: third runner is allowed", model.PlanFree, entitlements.ResourceRunners, 2, ""},
		{"free: fourth runner is refused with advice", model.PlanFree, entitlements.ResourceRunners, 3, "your free plan allows 3 runners: remove one or upgrade"},
		{"demo: no runners at all", model.PlanDemo, entitlements.ResourceRunners, 0, "does not include runners"},
		{"free: tenth token allowed", model.PlanFree, entitlements.ResourceAPITokens, 9, ""},
		{"free: eleventh token refused", model.PlanFree, entitlements.ResourceAPITokens, 10, "allows 10 API tokens"},
		{"free: sixth webhook refused", model.PlanFree, entitlements.ResourceWebhooks, 5, "allows 5 webhooks"},
		{"demo: no webhooks", model.PlanDemo, entitlements.ResourceWebhooks, 0, "does not include webhooks"},
		{"owner has unlimited webhooks", model.PlanOwner, entitlements.ResourceWebhooks, 99, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newSvc(t, tt.plan, map[entitlements.Resource]int64{tt.resource: tt.held}, 0)
			err := svc.CheckCount(ctxOf("t1"), tt.resource)
			if tt.refused == "" {
				require.NoError(t, err)
				return
			}
			requireRefused(t, err, tt.refused)
		})
	}
}

func TestService_Spend_DailyQuota(t *testing.T) {
	ctx := ctxOf("t1")
	svc := newSvc(t, model.PlanFree, nil, 0) // 20 agent runs a day
	for i := 0; i < 20; i++ {
		require.NoError(t, svc.Spend(ctx, entitlements.QuotaAgentRuns), "run %d", i+1)
	}
	requireRefused(t, svc.Spend(ctx, entitlements.QuotaAgentRuns), "allows 20 agent runs a day")

	// The refused call gave its use back, so usage stays at the cap.
	u, err := svc.Usage(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 20, u.AgentRunsToday)

	// Other quotas and other tenants are separate counters.
	require.NoError(t, svc.Spend(ctx, entitlements.QuotaProdChecks))
	require.NoError(t, svc.Spend(ctxOf("t2"), entitlements.QuotaAgentRuns))
}

func TestService_Spend_ResetsOnNextUTCDay(t *testing.T) {
	now := time.Date(2026, 12, 1, 23, 59, 0, 0, time.UTC)
	svc, err := entitlements.New(entitlements.Config{
		Plans: entitlements.StaticPlan(model.PlanDemo), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop(),
	}, entitlements.WithClock(func() time.Time { return now }))
	require.NoError(t, err)
	ctx := ctxOf("t1")
	for i := 0; i < 3; i++ { // demo: 3 prod checks a day
		require.NoError(t, svc.Spend(ctx, entitlements.QuotaProdChecks))
	}
	requireRefused(t, svc.Spend(ctx, entitlements.QuotaProdChecks), "3 production checks a day")
	now = now.Add(2 * time.Minute) // past midnight UTC
	require.NoError(t, svc.Spend(ctx, entitlements.QuotaProdChecks))
}

func TestService_Spend_ZeroAndUnlimited(t *testing.T) {
	ctx := ctxOf("t1")
	requireRefused(t, newSvc(t, model.PlanDemo, nil, 0).Spend(ctx, entitlements.QuotaAgentRuns), "does not include agent runs")
	owner := newSvc(t, model.PlanOwner, nil, 0)
	for i := 0; i < 1000; i++ {
		require.NoError(t, owner.Spend(ctx, entitlements.QuotaLLMCalls))
	}
}

func TestService_CheckStorage(t *testing.T) {
	const mb = int64(1) << 20
	tests := []struct {
		name    string
		plan    model.Plan
		used    int64
		add     int64
		refused string
	}{
		{"owner: unlimited", model.PlanOwner, 10000 * mb, 5 * mb, ""},
		{"free: fits under 500 MB", model.PlanFree, 490 * mb, 5 * mb, ""},
		{"free: over 500 MB", model.PlanFree, 498 * mb, 5 * mb, "allows 500 MB of files and pages (498 MB used)"},
		{"demo: 10 MB cap", model.PlanDemo, 8 * mb, 5 * mb, "allows 10 MB"},
		{"demo: small file fits", model.PlanDemo, 1 * mb, 1 * mb, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newSvc(t, tt.plan, nil, tt.used).CheckStorage(ctxOf("t1"), tt.add)
			if tt.refused == "" {
				require.NoError(t, err)
				return
			}
			requireRefused(t, err, tt.refused)
		})
	}
}
