package activities

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// --- inline mocks for gatherPlanningContext tests ---

// mockTaskSvcCtx implements task.Service. Only GetByID and List are wired;
// the remaining methods satisfy the interface with no-ops.
type mockTaskSvcCtx struct {
	getByIDTask *taskmodel.Task
	getByIDErr  error
	listTasks   []*taskmodel.Task
	listErr     error
}

func (m *mockTaskSvcCtx) GetByID(_ context.Context, _ string) (*taskmodel.Task, error) {
	return m.getByIDTask, m.getByIDErr
}

func (m *mockTaskSvcCtx) List(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return m.listTasks, m.listErr
}

// No-op methods to satisfy task.Service interface.
func (m *mockTaskSvcCtx) Create(_ context.Context, _ *task.CreateInput) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) GetByKey(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) ListSubtasks(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) Update(_ context.Context, _ string, _ *task.UpdateInput) (*taskmodel.Task, error) {
	return nil, nil
}
func (m *mockTaskSvcCtx) ReorderSubtask(_ context.Context, _ string, _ int) error { return nil }
func (m *mockTaskSvcCtx) Delete(_ context.Context, _ string) error                { return nil }
func (m *mockTaskSvcCtx) AddReference(_ context.Context, _, _, _ string) (*taskmodel.Reference, error) {
	return nil, nil
}
func (m *mockTaskSvcCtx) RemoveReference(_ context.Context, _, _ string) error { return nil }

// mockProjectSvcCtx implements project.Service. Only GetByID is wired.
type mockProjectSvcCtx struct {
	proj *projectmodel.Project
	err  error
}

func (m *mockProjectSvcCtx) GetByID(_ context.Context, _ string) (*projectmodel.Project, error) {
	return m.proj, m.err
}

// No-op methods to satisfy project.Service interface.
func (m *mockProjectSvcCtx) Create(_ context.Context, _ *project.CreateInput) (*projectmodel.Project, error) {
	return nil, nil
}
func (m *mockProjectSvcCtx) List(_ context.Context) ([]*projectmodel.Project, error) { return nil, nil }
func (m *mockProjectSvcCtx) Update(_ context.Context, _ string, _ *project.UpdateInput) (*projectmodel.Project, error) {
	return nil, nil
}
func (m *mockProjectSvcCtx) Delete(_ context.Context, _ string) error               { return nil }
func (m *mockProjectSvcCtx) SetStuckAfter(_ context.Context, _ string, _ int) error { return nil }

func (m *mockProjectSvcCtx) UpdateWorkflow(_ context.Context, _ string, _ *taskmodel.StatusWorkflow) error {
	return nil
}

// mockCodeSymbolQuerierCtx implements CodeSymbolQuerier for testing.
type mockCodeSymbolQuerierCtx struct {
	refs []agentmodel.CodeSymbolRef
	err  error
}

func (m *mockCodeSymbolQuerierCtx) FindByKeywords(_ context.Context, _, _ string, _ []string) ([]agentmodel.CodeSymbolRef, error) {
	return m.refs, m.err
}

func (m *mockTaskSvcCtx) SetTag(_ context.Context, _, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) RemoveTag(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) DescriptionHistory(_ context.Context, _ string) ([]*taskmodel.DescriptionChange, error) {
	return nil, nil
}

func (m *mockProjectSvcCtx) MarkReviewed(_ context.Context, _ string) (*projectmodel.Project, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) WorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) SubtaskCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockTaskSvcCtx) ProjectStepCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockTaskSvcCtx) Claim(_ context.Context, _ string, _ time.Duration) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) ClaimWaiting(_ context.Context, _ string, _ time.Duration, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskSvcCtx) Release(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockProjectSvcCtx) Areas(_ context.Context) ([]string, error) { return nil, nil }

func (m *mockProjectSvcCtx) ProjectIDsInAreas(_ context.Context, _ []string) ([]bson.ObjectID, error) {
	return nil, nil
}

func (m *mockProjectSvcCtx) AreaCounts(_ context.Context) ([]project.AreaCount, error) {
	return nil, nil
}

func (m *mockProjectSvcCtx) RenameArea(_ context.Context, _, _ string) (int, error) { return 0, nil }

func (m *mockTaskSvcCtx) RenewClaimFromSession(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (m *mockTaskSvcCtx) ReleaseHeldBy(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}
