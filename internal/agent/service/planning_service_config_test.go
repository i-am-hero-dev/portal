// Package service — planning_service_config_test.go tests PlanningConfig
// validation and the NewPlanningService constructor. Verifies that all required
// dependencies are checked and that the constructor produces a valid service.
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// validPlanningConfig returns a PlanningConfig with all required fields set
// using the mock types defined in planning_test_helpers_test.go.
func validPlanningConfig() PlanningConfig {
	return PlanningConfig{
		RunStorage:     &mockPlanningRunStorage{},
		TierChecker:    &mockTierChecker{},
		TaskService:    &mockPlanningTaskService{},
		TemporalClient: &mockTemporalClient{},
		Publisher:      &mockPlanningPublisher{},
		Logger:         zap.NewNop(),
	}
}

func TestPlanningConfig_Validate_AllRequired(t *testing.T) {
	cfg := validPlanningConfig()

	err := cfg.Validate()

	require.NoError(t, err)
}

func TestPlanningConfig_Validate_MissingRunStorage_Error(t *testing.T) {
	cfg := validPlanningConfig()
	cfg.RunStorage = nil

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "RunStorage is required")
}

func TestPlanningConfig_Validate_MissingTierChecker_Error(t *testing.T) {
	cfg := validPlanningConfig()
	cfg.TierChecker = nil

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "TierChecker is required")
}

func TestPlanningConfig_Validate_MissingTemporalClient_Error(t *testing.T) {
	cfg := validPlanningConfig()
	cfg.TemporalClient = nil

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "TemporalClient is required")
}

func TestPlanningConfig_Validate_MissingMultiple_Error(t *testing.T) {
	cfg := PlanningConfig{Logger: zap.NewNop()}

	err := cfg.Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "RunStorage is required")
	assert.Contains(t, err.Error(), "TierChecker is required")
	assert.Contains(t, err.Error(), "TaskService is required")
	assert.Contains(t, err.Error(), "TemporalClient is required")
	assert.Contains(t, err.Error(), "Publisher is required")
}

func TestNewPlanningService_HappyPath(t *testing.T) {
	cfg := validPlanningConfig()

	svc, err := NewPlanningService(cfg)

	require.NoError(t, err)
	require.NotNil(t, svc)
}

func TestNewPlanningService_InvalidConfig_ReturnsError(t *testing.T) {
	cfg := PlanningConfig{} // all nil

	svc, err := NewPlanningService(cfg)

	require.Error(t, err)
	assert.Nil(t, svc)
	assert.Contains(t, err.Error(), "planning service config")
}
