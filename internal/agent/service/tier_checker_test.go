// Package service — tier_checker_test.go tests BillingTierChecker which adapts
// billing.Service to the agent.TierChecker interface. Covers the happy path
// (Pro tier allowed), free tier blocked, and graceful degradation when billing
// is nil (dev/test environments).
package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/billing/model"
)

// mockBillingService is a minimal test double for billing.Service.
type mockBillingService struct {
	limits *model.TierLimits
	err    error
}

func (m *mockBillingService) GetSubscription(_ context.Context) (*model.Subscription, error) {
	return nil, nil
}

func (m *mockBillingService) GetTierLimits(_ context.Context) (*model.TierLimits, error) {
	return m.limits, m.err
}

func (m *mockBillingService) CheckProjectLimit(_ context.Context) error { return nil }

func (m *mockBillingService) ChangeTier(_ context.Context, _ model.Tier) (*model.Subscription, error) {
	return nil, nil
}

func (m *mockBillingService) CountProjects(_ context.Context) (int64, error) { return 0, nil }

func TestNewBillingTierChecker_NilBilling_LogsWarning(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	log := zap.New(core)

	checker := NewBillingTierChecker(nil, log)

	require.NotNil(t, checker)
	require.Equal(t, 1, logs.Len())
	assert.Contains(t, logs.All()[0].Message, "billing service not configured")
}

func TestCanUsePlanning_ProTier_ReturnsTrue(t *testing.T) {
	checker := NewBillingTierChecker(
		&mockBillingService{limits: &model.TierLimits{AutonomousPlanning: true}},
		zap.NewNop(),
	)

	allowed, err := checker.CanUsePlanning(context.Background())

	require.NoError(t, err)
	assert.True(t, allowed)
}

func TestCanUsePlanning_FreeTier_ReturnsFalse(t *testing.T) {
	checker := NewBillingTierChecker(
		&mockBillingService{limits: &model.TierLimits{AutonomousPlanning: false}},
		zap.NewNop(),
	)

	allowed, err := checker.CanUsePlanning(context.Background())

	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestCanUsePlanning_NilBilling_ReturnsTrue(t *testing.T) {
	checker := NewBillingTierChecker(nil, zap.NewNop())

	allowed, err := checker.CanUsePlanning(context.Background())

	require.NoError(t, err)
	assert.True(t, allowed, "nil billing should allow planning (graceful degradation)")
}

func TestCanUsePlanning_BillingError_ReturnsError(t *testing.T) {
	checker := NewBillingTierChecker(
		&mockBillingService{err: fmt.Errorf("billing unavailable")},
		zap.NewNop(),
	)

	_, err := checker.CanUsePlanning(context.Background())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "get tier limits")
}
