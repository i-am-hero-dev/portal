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
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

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

// An empty tenant is refused before any storage call.
func TestGatherContext_EmptyTenant_Rejected(t *testing.T) {
	a := &PlanningActivities{taskSvc: &mockTaskSvcCtx{getByIDTask: sampleTask()}, log: zaptest.NewLogger(t)}
	in := sampleInput()
	in.TenantID = ""
	out, err := a.gatherPlanningContext(context.Background(), in)
	require.Error(t, err)
	assert.Nil(t, out)
}
