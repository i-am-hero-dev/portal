// Package activities — gather_planning_context_test.go tests the gatherPlanningContext
// activity which fetches task details, code symbols, existing tasks, and project
// metadata in parallel to build a PlanningContext for the LLM analysis.
package activities

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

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
func (m *mockProjectSvcCtx) Delete(_ context.Context, _ string) error { return nil }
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

// testCtx returns a context with a short timeout so the heartbeat goroutine
// in gatherPlanningContext exits promptly. The errgroup-spawned heartbeat
// goroutine polls egCtx.Done() — which is derived from this context.
// The 50ms timeout is sufficient because mocked queries return instantly,
// while preventing the 5-second heartbeat ticker from firing.
func testCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 50*time.Millisecond)
}

func sampleTask() *taskmodel.Task {
	return &taskmodel.Task{
		ID:          bson.NewObjectID(),
		Key:         "HERO-42",
		Title:       "Add payment handler",
		Description: "Implement Stripe webhook processing",
		Status:      "todo",
		Priority:    "high",
	}
}

func sampleInput() GatherPlanningContextInput {
	return GatherPlanningContextInput{
		TenantID:  "tenant-1",
		ProjectID: bson.NewObjectID().Hex(),
		TaskID:    bson.NewObjectID().Hex(),
	}
}

func TestGatherContext_HappyPath_AllQueriesSucceed(t *testing.T) {
	tk := sampleTask()
	symbols := []agentmodel.CodeSymbolRef{
		{SymbolName: "HandleWebhook", FilePath: "internal/pay/handler.go", SymbolType: "function"},
	}
	siblings := []*taskmodel.Task{
		{ID: bson.NewObjectID(), Key: "HERO-1", Title: "Setup", Status: "done", Priority: "low"},
	}
	a := &PlanningActivities{
		taskSvc:           &mockTaskSvcCtx{getByIDTask: tk, listTasks: siblings},
		projSvc:           &mockProjectSvcCtx{proj: &projectmodel.Project{Name: "Alpha"}},
		codeSymbolQuerier: &mockCodeSymbolQuerierCtx{refs: symbols},
		log:               zaptest.NewLogger(t),
	}

	ctx, cancel := testCtx()
	defer cancel()

	out, err := a.gatherPlanningContext(ctx, sampleInput())
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, tk.ID.Hex(), out.Context.Task.ID)
	assert.Equal(t, "HERO-42", out.Context.Task.Key)
	assert.Equal(t, "high", out.Context.Task.Priority)
	assert.Len(t, out.Context.CodeSymbols, 1)
	assert.Equal(t, "HandleWebhook", out.Context.CodeSymbols[0].SymbolName)
	assert.Len(t, out.Context.ExistingTasks, 1)
	assert.Equal(t, "Alpha", out.Context.ProjectMeta.Name)
	assert.Greater(t, out.GatherDurationMs, int64(-1))
}

func TestGatherContext_TaskNotFound_ReturnsError(t *testing.T) {
	a := &PlanningActivities{
		taskSvc: &mockTaskSvcCtx{getByIDErr: fmt.Errorf("task not found")},
		log:     zaptest.NewLogger(t),
	}
	// Task fetch fails before errgroup starts — no heartbeat goroutine.
	out, err := a.gatherPlanningContext(context.Background(), sampleInput())
	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "task not found")
}

func TestGatherContext_KGQueryFails_PartialContext(t *testing.T) {
	tk := sampleTask()
	a := &PlanningActivities{
		taskSvc:           &mockTaskSvcCtx{getByIDTask: tk},
		projSvc:           &mockProjectSvcCtx{proj: &projectmodel.Project{Name: "Beta"}},
		codeSymbolQuerier: &mockCodeSymbolQuerierCtx{err: fmt.Errorf("neo4j refused")},
		log:               zaptest.NewLogger(t),
	}
	ctx, cancel := testCtx()
	defer cancel()

	out, err := a.gatherPlanningContext(ctx, sampleInput())
	require.NoError(t, err)
	assert.Equal(t, tk.ID.Hex(), out.Context.Task.ID)
	assert.Empty(t, out.Context.CodeSymbols, "should be empty on KG failure")
	assert.Equal(t, "Beta", out.Context.ProjectMeta.Name)
}

func TestGatherContext_ProjectMetaFails_PartialContext(t *testing.T) {
	tk := sampleTask()
	a := &PlanningActivities{
		taskSvc:           &mockTaskSvcCtx{getByIDTask: tk},
		projSvc:           &mockProjectSvcCtx{err: fmt.Errorf("project unavailable")},
		codeSymbolQuerier: nil,
		log:               zaptest.NewLogger(t),
	}
	ctx, cancel := testCtx()
	defer cancel()

	out, err := a.gatherPlanningContext(ctx, sampleInput())
	require.NoError(t, err)
	assert.Equal(t, tk.ID.Hex(), out.Context.Task.ID)
	assert.Empty(t, out.Context.ProjectMeta.Name, "empty on failure")
}

func TestGatherContext_AllOptionalFail_ReturnsTaskOnly(t *testing.T) {
	tk := sampleTask()
	a := &PlanningActivities{
		taskSvc:           &mockTaskSvcCtx{getByIDTask: tk, listErr: fmt.Errorf("timeout")},
		projSvc:           &mockProjectSvcCtx{err: fmt.Errorf("project db down")},
		codeSymbolQuerier: &mockCodeSymbolQuerierCtx{err: fmt.Errorf("neo4j down")},
		log:               zaptest.NewLogger(t),
	}
	ctx, cancel := testCtx()
	defer cancel()

	out, err := a.gatherPlanningContext(ctx, sampleInput())
	require.NoError(t, err)
	assert.Equal(t, "HERO-42", out.Context.Task.Key)
	assert.Empty(t, out.Context.CodeSymbols)
	assert.Empty(t, out.Context.ExistingTasks)
	assert.Empty(t, out.Context.ProjectMeta.Name)
}

func TestGatherContext_NilQuerier_SkipsCodeSymbols(t *testing.T) {
	tk := sampleTask()
	a := &PlanningActivities{
		taskSvc:           &mockTaskSvcCtx{getByIDTask: tk},
		projSvc:           nil,
		codeSymbolQuerier: nil,
		log:               zaptest.NewLogger(t),
	}
	ctx, cancel := testCtx()
	defer cancel()

	out, err := a.gatherPlanningContext(ctx, sampleInput())
	require.NoError(t, err)
	assert.Equal(t, tk.ID.Hex(), out.Context.Task.ID)
	assert.Empty(t, out.Context.CodeSymbols, "nil querier produces no symbols")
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

// An empty tenant is refused before any storage call (HERO-264).
func TestGatherContext_EmptyTenant_Rejected(t *testing.T) {
	a := &PlanningActivities{taskSvc: &mockTaskSvcCtx{getByIDTask: sampleTask()}, log: zaptest.NewLogger(t)}
	in := sampleInput()
	in.TenantID = ""
	out, err := a.gatherPlanningContext(context.Background(), in)
	require.Error(t, err)
	assert.Nil(t, out)
}
