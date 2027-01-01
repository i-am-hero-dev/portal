package service

// config_test_stubs_test.go — minimal test doubles for config validation tests.

import (
	"context"
	"time"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// mockTaskService implements task.Service for config validation tests.
// All methods return zero values — only used for nil-check validation.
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

func (m *mockTaskService) ReorderSubtask(_ context.Context, _ string, _ int) error {
	return nil
}
func (m *mockTaskService) Delete(_ context.Context, _ string) error { return nil }
func (m *mockTaskService) AddReference(_ context.Context, _, _, _ string) (*taskmodel.Reference, error) {
	return nil, nil
}
func (m *mockTaskService) RemoveReference(_ context.Context, _, _ string) error { return nil }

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
