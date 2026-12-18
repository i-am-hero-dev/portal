package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/tenant"
)

var _ billing.PlanService = (*BillingService)(nil)

// PlanOf returns the capacity plan of tenantID. It is the plan source of the
// entitlements service (HERO-260), called with no signed-in user (the rate
// limiter, workflows), so the tenant is passed explicitly.
//
// It never creates a subscription. Since migration 26 stamped owner on every
// account that existed before plans, a tenant without a record or with an
// empty plan is a new account and gets free (owner, 2026-12-02).
func (s *BillingService) PlanOf(ctx context.Context, tenantID string) (model.Plan, error) {
	sub, err := s.storage.FindByTenant(tenant.Set(ctx, tenantID))
	if errors.Is(err, billing.ErrSubscriptionNotFound) {
		return model.PlanFree, nil
	}
	if err != nil {
		return "", fmt.Errorf("plan of tenant: %w", err)
	}
	if sub.Plan == "" {
		return model.PlanFree, nil
	}
	return sub.Plan, nil
}

// SetPlan moves the current tenant to plan. Used by account provisioning
// (a demo account is created with PlanDemo) and by operators; it is not
// exposed to the account itself.
func (s *BillingService) SetPlan(ctx context.Context, plan model.Plan) (*model.Subscription, error) {
	if !plan.IsValid() {
		return nil, billing.ErrInvalidPlan
	}
	sub, err := s.GetSubscription(ctx)
	if err != nil {
		return nil, err
	}
	sub.Plan = plan
	sub.ChangedAt = s.timeFn()
	if err := s.storage.Update(ctx, sub); err != nil {
		return nil, fmt.Errorf("set plan: %w", err)
	}
	s.log.Info("plan changed", zap.String("tenantID", tenant.Get(ctx)), zap.String("plan", string(plan)))
	return sub, nil
}
