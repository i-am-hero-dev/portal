// Package billing provides billing domain types and interfaces.
package billing

import (
	"context"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrSubscriptionNotFound = errx.NotFound("subscription not found")
	ErrSubscriptionExists   = errx.Conflict("subscription already exists for tenant")
	ErrTierLimitExceeded    = errx.Forbidden("tier limit exceeded")
	ErrInvalidTier          = errx.Validation("invalid subscription tier")
	ErrNotOwnPlan           = errx.Forbidden("a shared tenant has no plan of its own: its owner's plan applies")
	ErrInvalidPlan          = errx.Validation("invalid plan")
)

// Service defines the billing business logic.
type Service interface {
	GetSubscription(ctx context.Context) (*model.Subscription, error)
	GetTierLimits(ctx context.Context) (*model.TierLimits, error)
	CheckProjectLimit(ctx context.Context) error
	ChangeTier(ctx context.Context, tier model.Tier) (*model.Subscription, error)
	CountProjects(ctx context.Context) (int64, error)
}

// PlanService is the capacity-plan side of billing (HERO-260). It is a
// separate interface so the tier-only consumers of Service stay untouched.
type PlanService interface {
	// PlanOf returns the capacity plan of a tenant; owner when the account
	// predates plans.
	PlanOf(ctx context.Context, tenantID string) (model.Plan, error)
	// Payer returns whose plan a tenant is on and every tenant on that plan.
	Payer(ctx context.Context, tenantID string) (userID string, tenantIDs []string, err error)
	// SetPlan moves the current tenant to a plan.
	SetPlan(ctx context.Context, plan model.Plan) (*model.Subscription, error)
}

// TenantOwners tells whose tenant it is (the tenant registry). For a personal
// tenant, and for an id the registry does not know, that is the id itself.
type TenantOwners interface {
	OwnerOf(ctx context.Context, tenantID string) (string, error)
	// OwnedBy lists the tenants a user owns, their personal one included.
	OwnedBy(ctx context.Context, userID string) ([]string, error)
}

// Storage defines the billing persistence operations.
type Storage interface {
	FindByTenant(ctx context.Context) (*model.Subscription, error)
	Create(ctx context.Context, sub *model.Subscription) error
	Update(ctx context.Context, sub *model.Subscription) error
	EnsureIndexes(ctx context.Context) error
}
