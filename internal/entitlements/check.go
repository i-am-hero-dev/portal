package entitlements

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/errx"
)

// Require implements Checker.
func (s *Service) Require(ctx context.Context, f Feature) error {
	acc, _, ok, err := s.account(ctx)
	if !ok {
		return err
	}
	switch f {
	case FeatureAPITokens:
		if !acc.Entitlements.CanAPITokens {
			return notIncluded(acc.Plan, "API tokens and MCP keys")
		}
	case FeaturePush:
		if !acc.Entitlements.Push {
			return notIncluded(acc.Plan, "push notifications")
		}
	}
	return nil
}

// CheckCount implements Checker.
func (s *Service) CheckCount(ctx context.Context, r Resource) error {
	acc, _, ok, err := s.account(ctx)
	if !ok {
		return err
	}
	max, noun := resourceLimit(acc.Entitlements, r)
	if max == model.Unlimited {
		return nil
	}
	if max == 0 {
		return notIncluded(acc.Plan, noun)
	}
	count, found := s.counts[r]
	if !found {
		return nil
	}
	n, err := count(ctx)
	if err != nil {
		return fmt.Errorf("count %s: %w", r, err)
	}
	if n >= int64(max) {
		return errx.Forbidden(fmt.Sprintf("your %s plan allows %d %s: remove one or upgrade", acc.Plan, max, noun))
	}
	return nil
}

// Spend implements Checker. The counter lives in Redis; an unreachable
// Redis lets the call through (logged) because a counter outage must not
// stop people working, unlike the pairing limiter, which guards guessing.
// The demo plan is the exception: it is open to anonymous visitors, so its
// caps are what protects the LLM bill and the counter fails closed there.
func (s *Service) Spend(ctx context.Context, q Quota) error {
	acc, tenantID, ok, err := s.account(ctx)
	if !ok {
		return err
	}
	max, noun := quotaLimit(acc.Entitlements, q)
	if max == model.Unlimited {
		return nil
	}
	if max == 0 {
		return notIncluded(acc.Plan, noun)
	}
	key := s.dayKey(tenantID, q)
	n, err := s.counters.Incr(ctx, key, dayTTL)
	if err != nil {
		if acc.Plan == model.PlanDemo {
			s.log.Warn("quota counter unavailable, refusing demo", zap.String("quota", string(q)), zap.Error(err))
			return errx.Forbidden("the demo is busy, try again in a minute")
		}
		s.log.Warn("quota counter unavailable, allowing", zap.String("quota", string(q)), zap.Error(err))
		return nil
	}
	if n > int64(max) {
		if derr := s.counters.Decr(ctx, key); derr != nil {
			s.log.Debug("give back refused quota use", zap.Error(derr))
		}
		return errx.Forbidden(fmt.Sprintf("your %s plan allows %d %s a day (UTC): try again tomorrow or upgrade", acc.Plan, max, noun))
	}
	return nil
}

// CheckStorage implements Checker.
func (s *Service) CheckStorage(ctx context.Context, addBytes int64) error {
	acc, _, ok, err := s.account(ctx)
	if !ok {
		return err
	}
	maxMB := acc.Entitlements.MaxStorageMB
	if maxMB == model.Unlimited {
		return nil
	}
	if maxMB == 0 {
		return notIncluded(acc.Plan, "file attachments")
	}
	if s.storageUsed == nil {
		return nil
	}
	used, err := s.storageUsed(ctx)
	if err != nil {
		return fmt.Errorf("measure attachment storage: %w", err)
	}
	if used+addBytes > int64(maxMB)<<20 {
		return errx.Forbidden(fmt.Sprintf("your %s plan allows %d MB of files and pages (%d MB used): delete files or pages, or upgrade", acc.Plan, maxMB, used>>20))
	}
	return nil
}

// notIncluded is the refusal for a feature or resource whose cap is zero.
func notIncluded(plan model.Plan, what string) error {
	return errx.Forbidden(fmt.Sprintf("your %s plan does not include %s: upgrade to use them", plan, what))
}
