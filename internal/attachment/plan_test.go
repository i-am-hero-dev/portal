package attachment

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/tenant"
)

// The storage cap counts what the tenant already holds plus the new file.
func TestService_CheckPlan_Storage(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	const mb = 1 << 20
	tests := []struct {
		name    string
		plan    model.Plan
		used    int64
		size    int
		refused string
	}{
		{"owner: unlimited", model.PlanOwner, 9000 * mb, 5 * mb, ""},
		{"demo: file fits in 10 MB", model.PlanDemo, 4 * mb, 5 * mb, ""},
		{"demo: file would pass 10 MB", model.PlanDemo, 6 * mb, 5 * mb, "allows 10 MB of files and pages (6 MB used)"},
		{"free: 500 MB cap", model.PlanFree, 499 * mb, 2 * mb, "allows 500 MB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ents, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(tt.plan), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
			require.NoError(t, err)
			ents.SetStorageUsed(func(context.Context, []string) (int64, error) { return tt.used, nil })
			s := (&Service{}).WithEntitlements(ents)
			err = s.checkPlan(ctx, tt.size)
			if tt.refused == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.refused)
		})
	}
	require.NoError(t, (&Service{}).checkPlan(ctx, 5*mb), "no plan wired: no limit")
}
