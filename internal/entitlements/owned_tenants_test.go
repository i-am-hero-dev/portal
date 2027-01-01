package entitlements_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// held is what each tenant holds; sum adds up those asked for.
type held map[string]int64

func (h held) sum(_ context.Context, tenantIDs []string) (n int64, err error) {
	for _, id := range tenantIDs {
		n += h[id]
	}
	return n, nil
}

// alice has a personal tenant and two shared ones, all on her free plan.
func ownerSvc(t *testing.T, webhooks, bytes held) *entitlements.Service {
	t.Helper()
	svc, err := entitlements.New(entitlements.Config{Plans: plansOf{}, Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	svc.SetTenantsCounter(entitlements.ResourceWebhooks, webhooks.sum)
	svc.SetStorageUsed(bytes.sum)
	return svc
}

// Owning more tenants does not multiply the plan: webhooks, files and production
// checks of all three count against it once, wherever the request comes from.
func TestOwnedTenants_ShareOnePlan(t *testing.T) {
	free := model.PlanFree.Entitlements()
	hooks := held{"alice": 1, "team": 1, "family": int64(free.MaxWebhooks) - 2, "bob": 1}
	files := held{"alice": 100 << 20, "team": 150 << 20, "family": int64(free.MaxStorageMB-250) << 20, "bob": 1 << 20}
	svc := ownerSvc(t, hooks, files)
	everywhere := map[string]context.Context{
		" in all your tenants":           in("alice", "alice"),
		" in all tenants of its owner":   in("team", "alice"),
		" in all tenants of its owner (": in("family", "bob"),
	}
	for where, ctx := range everywhere {
		requireRefused(t, svc.CheckStorage(ctx, 1), where)
	}
	requireRefused(t, svc.CheckCount(in("alice", "alice"), entitlements.ResourceWebhooks), "your free plan allows 5 webhooks in all your tenants: remove one")
	requireRefused(t, svc.CheckCount(in("team", "bob"), entitlements.ResourceWebhooks), "this tenant's free plan allows 5 webhooks in all tenants of its owner: remove one")
	require.NoError(t, svc.CheckCount(in("bob", "bob"), entitlements.ResourceWebhooks), "another person's tenant is not touched")
	require.NoError(t, svc.CheckStorage(in("bob", "bob"), 1))

	hooks["family"]--
	require.NoError(t, svc.CheckCount(in("team", "bob"), entitlements.ResourceWebhooks), "room made in one tenant is room in all")

	for i := range free.MaxProdChecksPerDay {
		require.NoError(t, svc.Spend(in([]string{"alice", "team", "family"}[i%3], "alice"), entitlements.QuotaProdChecks))
	}
	for _, id := range []string{"alice", "team", "family"} {
		requireRefused(t, svc.Spend(in(id, "alice"), entitlements.QuotaProdChecks), "prod")
	}
	require.NoError(t, svc.Spend(in("bob", "bob"), entitlements.QuotaProdChecks))

	for _, id := range []string{"alice", "team"} {
		u, err := svc.Usage(in(id, "alice"))
		require.NoError(t, err)
		assert.Equal(t, 3, u.Tenants)
		assert.EqualValues(t, free.MaxWebhooks-1, u.Webhooks)
		assert.EqualValues(t, free.MaxStorageMB, u.StorageMB)
		assert.EqualValues(t, free.MaxProdChecksPerDay, u.ProdChecksToday)
	}
}

// A person with one tenant sees and gets what they did before.
func TestOwnedTenants_OnePersonalTenantIsUnchanged(t *testing.T) {
	free := model.PlanFree.Entitlements()
	svc := ownerSvc(t, held{"bob": int64(free.MaxWebhooks)}, held{"bob": int64(free.MaxStorageMB) << 20})
	requireRefused(t, svc.CheckCount(in("bob", "bob"), entitlements.ResourceWebhooks), "your free plan allows 5 webhooks: remove one")
	requireRefused(t, svc.CheckStorage(in("bob", "bob"), 1), "of files and pages (500 MB used)")
	u, err := svc.Usage(in("bob", "bob"))
	require.NoError(t, err)
	assert.Equal(t, 1, u.Tenants)
}
