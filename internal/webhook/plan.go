package webhook

import (
	"context"

	"iamhero.dev/internal/entitlements"
)

// SetEntitlements makes creating a webhook (outgoing or inbound) respect the
// plan's webhook cap (HERO-260). Set by the hub; nil = no plan limit.
func (s *Service) SetEntitlements(c entitlements.Checker) { s.plan = c }

// Count is how many webhooks the current tenant has, outgoing and inbound
// together: the plan counts both as "webhooks".
func (s *Service) Count(ctx context.Context) (int64, error) {
	subs, err := s.store.ListSubscriptions(ctx)
	if err != nil {
		return 0, err
	}
	hooks, err := s.store.ListHooks(ctx)
	if err != nil {
		return 0, err
	}
	return int64(len(subs) + len(hooks)), nil
}

func (s *Service) checkPlan(ctx context.Context) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.CheckCount(ctx, entitlements.ResourceWebhooks)
}
