// Package service — tier_checker.go implements agent.TierChecker as an adapter
// around billing.Service. This adapter decouples the agent domain from billing
// internals — the agent only asks "can this tenant use planning?" without
// knowing about tiers, subscription models, or billing storage.
package service

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/billing"
)

// Compile-time interface assertion.
var _ agent.TierChecker = (*BillingTierChecker)(nil)

// BillingTierChecker adapts billing.Service to the agent.TierChecker interface.
// If billing is not configured (nil service), planning is allowed by default
// for development convenience — a warning is logged on construction.
type BillingTierChecker struct {
	billingSvc billing.Service
	log        *zap.Logger
}

// NewBillingTierChecker creates a TierChecker backed by billing.Service.
// If billingSvc is nil, all planning requests are allowed (graceful degradation
// for development/testing). A warning is logged so the permissive mode is visible.
func NewBillingTierChecker(billingSvc billing.Service, log *zap.Logger) *BillingTierChecker {
	if billingSvc == nil {
		log.Warn("billing service not configured — planning tier check disabled (all requests allowed)")
	}
	return &BillingTierChecker{
		billingSvc: billingSvc,
		log:        log.Named("tier-checker"),
	}
}

// CanUsePlanning checks if the current tenant's subscription tier supports
// autonomous planning. Returns true if the tier has AutonomousPlanning enabled.
func (c *BillingTierChecker) CanUsePlanning(ctx context.Context) (bool, error) {
	// Graceful degradation: allow planning when billing is not wired.
	if c.billingSvc == nil {
		return true, nil
	}

	limits, err := c.billingSvc.GetTierLimits(ctx)
	if err != nil {
		return false, fmt.Errorf("get tier limits: %w", err)
	}

	return limits.AutonomousPlanning, nil
}
