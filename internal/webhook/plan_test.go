package webhook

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

// Both outgoing subscriptions and inbound hooks count as "webhooks" (HERO-260).
func TestService_CheckPlan(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	tests := []struct {
		name    string
		plan    model.Plan
		held    int64
		refused string
	}{
		{"owner: unlimited", model.PlanOwner, 100, ""},
		{"free: under the cap", model.PlanFree, 4, ""},
		{"free: at the cap", model.PlanFree, 5, "your free plan allows 5 webhooks: remove one or upgrade"},
		{"demo: none allowed", model.PlanDemo, 0, "does not include webhooks"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ents, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(tt.plan), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
			require.NoError(t, err)
			ents.SetTenantsCounter(entitlements.ResourceWebhooks, func(context.Context, []string) (int64, error) { return tt.held, nil })
			s := &Service{}
			s.SetEntitlements(ents)
			err = s.checkPlan(ctx)
			if tt.refused == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.refused)
		})
	}
	require.NoError(t, (&Service{}).checkPlan(ctx), "no plan wired: no limit")
}
