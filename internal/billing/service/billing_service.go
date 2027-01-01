// Package service provides billing business logic.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ billing.Service = (*BillingService)(nil)

// Config holds service dependencies.
type Config struct {
	Storage        billing.Storage
	ProjectStorage project.Storage
	Logger         *zap.Logger
	Publisher      event.Publisher
	// Owners tells whose plan a shared tenant is on. Required: without it such a
	// tenant would quietly be on free.
	Owners billing.TenantOwners
}

// Validate checks that all required dependencies are set.
func (c Config) Validate() error {
	var errs []string
	if c.Storage == nil {
		errs = append(errs, "Storage is required")
	}
	if c.ProjectStorage == nil {
		errs = append(errs, "ProjectStorage is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if c.Publisher == nil {
		errs = append(errs, "Publisher is required")
	}
	if c.Owners == nil {
		errs = append(errs, "Owners is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("billing service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// BillingService implements billing.Service.
type BillingService struct {
	storage        billing.Storage
	projectStorage project.Storage
	log            *zap.Logger
	publisher      event.Publisher
	owners         billing.TenantOwners
	timeFn         func() time.Time
}

// SetTimeFn sets the time function for testing.
func (s *BillingService) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// New creates a new BillingService.
func New(cfg Config) (*BillingService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &BillingService{
		storage:        cfg.Storage,
		projectStorage: cfg.ProjectStorage,
		log:            cfg.Logger,
		publisher:      cfg.Publisher,
		owners:         cfg.Owners,
		timeFn:         utc.DefaultTimeFn(),
	}, nil
}

// GetSubscription returns the subscription the current tenant is on, creating a
// default Free one if not found. A shared tenant is on its owner's.
func (s *BillingService) GetSubscription(ctx context.Context) (*model.Subscription, error) {
	payer, err := s.payerID(ctx, tenant.MustGet(ctx))
	if err != nil {
		return nil, err
	}
	ctx = tenant.Set(ctx, payer)
	sub, err := s.storage.FindByTenant(ctx)
	if err == nil {
		return sub, nil
	}

	if !errors.Is(err, billing.ErrSubscriptionNotFound) {
		return nil, fmt.Errorf("get subscription: %w", err)
	}

	// Lazy initialization: create default Free subscription
	tenantID := tenant.MustGet(ctx)
	now := s.timeFn()
	sub = &model.Subscription{
		TenantID:  tenantID,
		Tier:      model.TierFree,
		Plan:      model.PlanFree, // new accounts start on free (owner, 2026-12-02); existing ones got owner in migration 26
		ChangedAt: now,
	}

	if err := s.storage.Create(ctx, sub); err != nil {
		// Handle race condition: another request created the subscription concurrently.
		if errors.Is(err, billing.ErrSubscriptionExists) {
			return s.storage.FindByTenant(ctx)
		}
		return nil, fmt.Errorf("create default subscription: %w", err)
	}

	logctx.L(ctx, s.log).Info("created default free subscription", zap.String("tenantID", tenantID))
	return sub, nil
}

// GetTierLimits returns the limits for the current tenant's tier.
func (s *BillingService) GetTierLimits(ctx context.Context) (*model.TierLimits, error) {
	sub, err := s.GetSubscription(ctx)
	if err != nil {
		return nil, err
	}
	limits := sub.Tier.Limits()
	return &limits, nil
}

// CheckProjectLimit checks if the current tenant can create another project.
func (s *BillingService) CheckProjectLimit(ctx context.Context) error {
	sub, err := s.GetSubscription(ctx)
	if err != nil {
		return err
	}

	limits := sub.Tier.Limits()
	if limits.MaxProjects == 0 {
		return nil // unlimited
	}

	count, err := s.projectStorage.CountByTenant(ctx)
	if err != nil {
		return fmt.Errorf("count projects: %w", err)
	}

	if count >= int64(limits.MaxProjects) {
		return billing.ErrTierLimitExceeded
	}
	return nil
}

// ChangeTier changes the tenant's subscription tier.
func (s *BillingService) ChangeTier(ctx context.Context, tier model.Tier) (*model.Subscription, error) {
	if !tier.IsValid() {
		return nil, billing.ErrInvalidTier
	}

	sub, err := s.ownSubscription(ctx)
	if err != nil {
		return nil, err
	}

	sub.PreviousTier = sub.Tier
	sub.Tier = tier
	sub.ChangedAt = s.timeFn()

	if err := s.storage.Update(ctx, sub); err != nil {
		return nil, fmt.Errorf("change tier: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "billing.tier.changed", tenantID, map[string]string{
		"previousTier": string(sub.PreviousTier),
		"newTier":      string(sub.Tier),
	})

	return sub, nil
}

// CountProjects returns the number of projects for the current tenant.
func (s *BillingService) CountProjects(ctx context.Context) (int64, error) {
	return s.projectStorage.CountByTenant(ctx)
}

func (s *BillingService) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "billing-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Error("publish event", zap.Error(err), zap.String("type", eventType))
	}
}
