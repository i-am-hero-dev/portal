package activities

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/agent/model"
	llmmodel "iamhero.dev/internal/llm/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// --- inline mocks for config validation tests ---

// mockTaskService satisfies task.Service with no-op methods.
type mockTaskService struct{}

func (m *mockTaskService) Create(_ context.Context, _ *task.CreateInput) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) GetByID(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) GetByKey(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) List(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) ListSubtasks(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) Update(_ context.Context, _ string, _ *task.UpdateInput) (*taskmodel.Task, error) {
	return nil, nil
}
func (m *mockTaskService) ReorderSubtask(_ context.Context, _ string, _ int) error { return nil }
func (m *mockTaskService) Delete(_ context.Context, _ string) error                { return nil }
func (m *mockTaskService) AddReference(_ context.Context, _, _, _ string) (*taskmodel.Reference, error) {
	return nil, nil
}
func (m *mockTaskService) RemoveReference(_ context.Context, _, _ string) error { return nil }

// mockLLMClient satisfies llm.Client.
type mockLLMClient struct{}

func (m *mockLLMClient) Complete(_ context.Context, _ *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
	return nil, nil
}

func (m *mockLLMClient) Close() error { return nil }

// mockCodeSymbolQuerier satisfies CodeSymbolQuerier.
type mockCodeSymbolQuerier struct{}

func (m *mockCodeSymbolQuerier) FindByKeywords(_ context.Context, _, _ string, _ []string) ([]model.CodeSymbolRef, error) {
	return nil, nil
}

func fullConfig(t *testing.T) PlanningActivitiesConfig {
	t.Helper()
	return PlanningActivitiesConfig{
		TaskService:       &mockTaskService{},
		LLMClient:         &mockLLMClient{},
		PlanStorage:       &stubPlanStorage{},
		RunStorage:        &stubPlanningRunStorage{},
		Logger:            zaptest.NewLogger(t),
		CodeSymbolQuerier: &mockCodeSymbolQuerier{},
	}
}

func TestPlanningActivitiesConfig_Validate_AllRequired(t *testing.T) {
	// Empty config should report all required fields.
	err := PlanningActivitiesConfig{}.Validate()
	require.Error(t, err)

	msg := err.Error()
	assert.Contains(t, msg, "TaskService is required")
	assert.Contains(t, msg, "LLMClient is required")
	assert.Contains(t, msg, "PlanStorage is required")
	assert.Contains(t, msg, "RunStorage is required")
	assert.Contains(t, msg, "Logger is required")
}

func TestPlanningActivitiesConfig_Validate_OptionalFields(t *testing.T) {
	// Config with only required fields — optional fields nil.
	cfg := PlanningActivitiesConfig{
		TaskService: &mockTaskService{},
		LLMClient:   &mockLLMClient{},
		PlanStorage: &stubPlanStorage{},
		RunStorage:  &stubPlanningRunStorage{},
		Logger:      zaptest.NewLogger(t),
		// ProjectService, CodeSymbolQuerier, Publisher all nil — optional.
	}

	err := cfg.Validate()
	require.NoError(t, err)
}

func TestNewPlanningActivities_HappyPath(t *testing.T) {
	cfg := fullConfig(t)

	act, err := NewPlanningActivities(cfg)

	require.NoError(t, err)
	require.NotNil(t, act)
	assert.NotNil(t, act.taskSvc)
	assert.NotNil(t, act.llmClient)
	assert.NotNil(t, act.planStorage)
	assert.NotNil(t, act.runStorage)
	assert.NotNil(t, act.log)
	assert.NotNil(t, act.codeSymbolQuerier)
	assert.Nil(t, act.publisher, "publisher is optional")
}

func TestNewPlanningActivities_InvalidConfig_ReturnsError(t *testing.T) {
	act, err := NewPlanningActivities(PlanningActivitiesConfig{})

	require.Error(t, err)
	assert.Nil(t, act)
	assert.Contains(t, err.Error(), "planning activities config")
}

func (m *mockTaskService) SetTag(_ context.Context, _, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) RemoveTag(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) DescriptionHistory(_ context.Context, _ string) ([]*taskmodel.DescriptionChange, error) {
	return nil, nil
}

func (m *mockTaskService) WorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) SubtaskCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockTaskService) ProjectStepCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockTaskService) Claim(_ context.Context, _ string, _ time.Duration) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) ClaimWaiting(_ context.Context, _ string, _ time.Duration, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) Release(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskService) RenewClaimFromSession(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (m *mockTaskService) ReleaseHeldBy(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}
