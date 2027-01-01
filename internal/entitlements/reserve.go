package entitlements

import (
	"context"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Reserve counts one use of q today, like Spend, and returns how to give that
// use back when what it was for did not happen. giveBack is never nil, works
// once, and returns the use to the day it was counted on.
//
// The counter lives in Redis; an unreachable Redis lets the call through
// (logged) because a counter outage must not stop people working, unlike the
// pairing limiter, which guards guessing.
// The demo plan is the exception: it is open to anonymous visitors, so its
// caps are what protects the LLM bill and the counter fails closed there.
func (s *Service) Reserve(ctx context.Context, q Quota) (giveBack func(context.Context), err error) {
	none := func(context.Context) {}
	acc, userID, ok, err := s.account(ctx, q.personal())
	if !ok {
		return none, err
	}
	max, noun := quotaLimit(acc.Entitlements, q)
	if max == model.Unlimited {
		return none, nil
	}
	if max == 0 {
		return none, notIncluded(whosePlan(ctx, q.personal(), acc.Plan), noun)
	}
	if !q.personal() {
		if userID, _, err = s.plans.Payer(ctx, userID); err != nil {
			return none, fmt.Errorf("whose plan the tenant is on: %w", err)
		}
	}
	key := s.dayKey(userID, q)
	n, err := s.counters.Incr(ctx, key, dayTTL)
	if err != nil {
		if acc.Plan == model.PlanDemo {
			logctx.L(ctx, s.log).Warn("quota counter unavailable, refusing demo", zap.String("quota", string(q)), zap.Error(err))
			return none, errx.Forbidden("the demo is busy, try again in a minute")
		}
		logctx.L(ctx, s.log).Warn("quota counter unavailable, allowing", zap.String("quota", string(q)), zap.Error(err))
		return none, nil
	}
	if n > int64(max) {
		if derr := s.counters.Decr(ctx, key); derr != nil {
			logctx.L(ctx, s.log).Debug("give back refused quota use", zap.Error(derr))
		}
		return none, errx.Forbidden(fmt.Sprintf("%s plan allows %d %s a day (UTC): try again tomorrow or upgrade", whosePlan(ctx, q.personal(), acc.Plan), max, noun))
	}
	var once sync.Once
	return func(ctx context.Context) {
		once.Do(func() {
			if derr := s.counters.Decr(ctx, key); derr != nil {
				logctx.L(ctx, s.log).Warn("give back quota use", zap.String("quota", string(q)), zap.Error(derr))
			}
		})
	}, nil
}
