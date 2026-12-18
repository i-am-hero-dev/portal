package service

import (
	"context"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/runner/model"
)

// SetEntitlements makes pairing refuse runners past the plan's cap
// (HERO-260). Set by the hub; nil keeps today's no-limit behaviour.
func (s *Service) SetEntitlements(c entitlements.Checker) { s.plan = c }

// SetEntitlements makes queuing a run count against the plan's daily agent
// run allowance (HERO-260). Set by the hub; nil = no limit.
func (s *Runs) SetEntitlements(c entitlements.Checker) { s.plan = c }

// checkRunnerPlan refuses a new runner when the plan's cap is reached.
func (s *Service) checkRunnerPlan(ctx context.Context) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.CheckCount(ctx, entitlements.ResourceRunners)
}

// spendRun counts a queued run against the day's allowance. Test runs are
// dummies that never reach an agent, so they are free.
func (s *Runs) spendRun(ctx context.Context, mode string) error {
	if s.plan == nil || mode == model.ModeTest {
		return nil
	}
	return s.plan.Spend(ctx, entitlements.QuotaAgentRuns)
}
