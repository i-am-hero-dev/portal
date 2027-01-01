package webhook

import (
	"context"

	"iamhero.dev/internal/entitlements"
)

// SetEntitlements makes creating a webhook (outgoing or inbound) respect the
// plan's webhook cap (HERO-260). Set by the hub; nil = no plan limit.
func (s *Service) SetEntitlements(c entitlements.Checker) { s.plan = c }

// Count is how many webhooks these tenants have (those of one owner, who has
// one cap), outgoing and inbound together: the plan counts both as "webhooks".
func (s *Service) Count(ctx context.Context, tenantIDs []string) (int64, error) {
	return s.store.CountIn(ctx, tenantIDs)
}

func (s *Service) checkPlan(ctx context.Context) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.CheckCount(ctx, entitlements.ResourceWebhooks)
}
