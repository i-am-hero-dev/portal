// Package service — plan_review_service_config_test.go tests PlanReviewConfig
// validation and the NewPlanReviewService constructor. Verifies that all
// required dependencies are checked and the constructor wires them correctly.
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// validPlanReviewConfig returns a PlanReviewConfig with all required fields set.
// Uses mockPlanStorage from plan_review_test_helpers_test.go and other mocks
// from planning_test_helpers_test.go.
func validPlanReviewConfig() PlanReviewConfig {
	return PlanReviewConfig{
		PlanStorage:    &mockPlanStorage{},
		RunStorage:     &mockPlanningRunStorage{},
		TaskService:    &mockPlanningTaskService{},
		TemporalClient: &mockTemporalClient{},
		Publisher:      &mockPlanningPublisher{},
		Logger:         zap.NewNop(),
	}
}

func TestPlanReviewConfig_Validate_AllRequired(t *testing.T) {
	cfg := validPlanReviewConfig()

	err := cfg.Validate()

	require.NoError(t, err)
}

func TestPlanReviewConfig_Validate_MissingPlanStorage_Error(t *testing.T) {
	cfg := validPlanReviewConfig()
	cfg.PlanStorage = nil

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "PlanStorage is required")
}

func TestPlanReviewConfig_Validate_MissingTemporalClient_Error(t *testing.T) {
	cfg := validPlanReviewConfig()
	cfg.TemporalClient = nil

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "TemporalClient is required")
}

func TestPlanReviewConfig_Validate_MissingMultiple_Error(t *testing.T) {
	cfg := PlanReviewConfig{Logger: zap.NewNop()}

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "PlanStorage is required")
	assert.Contains(t, err.Error(), "RunStorage is required")
	assert.Contains(t, err.Error(), "TaskService is required")
	assert.Contains(t, err.Error(), "TemporalClient is required")
	assert.Contains(t, err.Error(), "Publisher is required")
}

func TestNewPlanReviewService_HappyPath(t *testing.T) {
	cfg := validPlanReviewConfig()

	svc, err := NewPlanReviewService(cfg)

	require.NoError(t, err)
	require.NotNil(t, svc)
}

func TestNewPlanReviewService_InvalidConfig_ReturnsError(t *testing.T) {
	cfg := PlanReviewConfig{} // all nil

	svc, err := NewPlanReviewService(cfg)

	require.Error(t, err)
	assert.Nil(t, svc)
	assert.Contains(t, err.Error(), "plan review service config")
}
