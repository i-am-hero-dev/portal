package service

import (
	"context"

	"iamhero.dev/internal/entitlements"
)

// SetEntitlements makes Subscribe refuse accounts whose plan has no push
// notifications (HERO-260). Set by the hub; nil = no plan limit.
func (s *Service) SetEntitlements(c entitlements.Checker) { s.plan = c }

func (s *Service) checkPlan(ctx context.Context) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.Require(ctx, entitlements.FeaturePush)
}
