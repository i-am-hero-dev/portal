package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

var _ billing.PlanService = (*BillingService)(nil)

// PlanOf returns the capacity plan of tenantID. It is the plan source of the
// entitlements service (HERO-260), called with no signed-in user (the rate
// limiter, workflows), so the tenant is passed explicitly.
//
// It never creates a subscription. Since migration 26 stamped owner on every
// account that existed before plans, a tenant without a record or with an
// empty plan is a new account and gets free (owner, 2026-12-02). A shared
// tenant has the plan of its owner.
func (s *BillingService) PlanOf(ctx context.Context, tenantID string) (model.Plan, error) {
	payer, err := s.payerID(ctx, tenantID)
	if err != nil {
		return "", err
	}
	sub, err := s.storage.FindByTenant(tenant.Set(ctx, payer))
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
	sub, err := s.ownSubscription(ctx)
	if err != nil {
		return nil, err
	}
	sub.Plan = plan
	sub.ChangedAt = s.timeFn()
	if err := s.storage.Update(ctx, sub); err != nil {
		return nil, fmt.Errorf("set plan: %w", err)
	}
	logctx.L(ctx, s.log).Info("plan changed", zap.String("tenantID", tenant.Get(ctx)), zap.String("plan", string(plan)))
	return sub, nil
}

// Payer returns the owner of tenantID and all tenants that person owns: what
// they share is counted together against the one plan.
func (s *BillingService) Payer(ctx context.Context, tenantID string) (userID string, tenantIDs []string, err error) {
	if userID, err = s.payerID(ctx, tenantID); err != nil {
		return "", nil, err
	}
	if tenantIDs, err = s.owners.OwnedBy(ctx, userID); err != nil {
		return "", nil, fmt.Errorf("tenants of owner: %w", err)
	}
	return userID, tenantIDs, nil
}

// payerID is whose plan tenantID is on: its owner's. A person in their own
// tenant costs no lookup, because that tenant's id is their id.
func (s *BillingService) payerID(ctx context.Context, tenantID string) (string, error) {
	if actor.Owner(ctx) == tenantID {
		return tenantID, nil
	}
	owner, err := s.owners.OwnerOf(ctx, tenantID)
	if err != nil {
		return "", fmt.Errorf("owner of tenant: %w", err)
	}
	return owner, nil
}

// ownSubscription is GetSubscription for a change: refused in a shared tenant,
// where it would change the owner's plan from under a member's hands.
func (s *BillingService) ownSubscription(ctx context.Context) (*model.Subscription, error) {
	payer, err := s.payerID(ctx, tenant.MustGet(ctx))
	if err != nil {
		return nil, err
	}
	if payer != tenant.MustGet(ctx) {
		return nil, billing.ErrNotOwnPlan
	}
	return s.GetSubscription(ctx)
}
