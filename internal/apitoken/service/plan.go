package service

import (
	"context"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/entitlements"
)

// SetEntitlements makes Create refuse tokens the account's plan does not
// allow (HERO-260). Set by the hub; nil keeps today's no-limit behaviour.
func (s *Service) SetEntitlements(c entitlements.Checker) { s.plan = c }

// checkPlan applies the plan: some plans have no API tokens or MCP keys at
// all (demo), the others cap how many active ones exist.
func (s *Service) checkPlan(ctx context.Context, in *apitoken.CreateInput) error {
	if s.plan == nil || in.System {
		return nil
	}
	if err := s.plan.Require(ctx, entitlements.FeatureAPITokens); err != nil {
		return err
	}
	return s.plan.CheckCount(ctx, entitlements.ResourceAPITokens)
}
