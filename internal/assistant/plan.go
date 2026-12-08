package assistant

import "iamhero.dev/internal/entitlements"

// WithEntitlements makes every turn count against the account's daily AI
// call allowance (HERO-260). Without it turns are not limited by plan; the
// per-day dollar cap (Config.DayUSD) applies either way.
func (s *Service) WithEntitlements(c entitlements.Checker) *Service {
	s.plan = c
	return s
}
