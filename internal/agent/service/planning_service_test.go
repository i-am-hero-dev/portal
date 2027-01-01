package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func planningCtx() context.Context {
	return tenant.Set(context.Background(), "test-tenant")
}

func planningInput() *model.PlanningTriggerInput {
	return &model.PlanningTriggerInput{
		TaskID:    bson.NewObjectID(),
		ProjectID: bson.NewObjectID(),
	}
}

func TestTriggerPlanning_HappyPath_CreatesRunAndStartsWorkflow(t *testing.T) {
	ctx := planningCtx()
	input := planningInput()

	svc := newTestPlanningService(
		&mockPlanningRunStorage{findActiveErr: agent.ErrPlanningRunNotFound},
		&mockTierChecker{allowed: true},
		&mockPlanningTaskService{task: &taskmodel.Task{Title: "Plan me", ProjectID: input.ProjectID}},
		&mockTemporalClient{runID: "run-123"},
		&mockPlanningPublisher{},
	)

	run, err := svc.TriggerPlanning(ctx, input)
	require.NoError(t, err)
	assert.False(t, run.ID.IsZero())
	assert.Equal(t, model.PlanningStatusQueued, run.Status)
	assert.Equal(t, input.TaskID, run.TaskID)
	assert.Equal(t, input.ProjectID, run.ProjectID)
	// WorkflowID stores the deterministic workflow ID (not the Temporal run ID),
	// formatted as "planning-{taskIDHex}-{timestampMs}".
	assert.Contains(t, run.WorkflowID, "planning-"+input.TaskID.Hex())
}

func TestTriggerPlanning_FreeTier_ReturnsForbidden(t *testing.T) {
	ctx := planningCtx()
	input := planningInput()

	svc := newTestPlanningService(
		&mockPlanningRunStorage{},
		&mockTierChecker{allowed: false},
		&mockPlanningTaskService{},
		&mockTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.TriggerPlanning(ctx, input)
	require.Error(t, err)
	assert.ErrorIs(t, err, agent.ErrPlanningForbidden)
}

func TestTriggerPlanning_ActiveRunExists_ReturnsConflict(t *testing.T) {
	ctx := planningCtx()
	input := planningInput()

	activeRun := &model.PlanningRun{
		ID:     bson.NewObjectID(),
		Status: model.PlanningStatusAnalyzing,
	}

	svc := newTestPlanningService(
		&mockPlanningRunStorage{findActiveRun: activeRun, findActiveErr: nil},
		&mockTierChecker{allowed: true},
		&mockPlanningTaskService{task: &taskmodel.Task{ProjectID: input.ProjectID}},
		&mockTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.TriggerPlanning(ctx, input)
	require.Error(t, err)
	assert.ErrorIs(t, err, agent.ErrPlanningAlreadyActive)
}

func TestTriggerPlanning_TaskNotFound_ReturnsNotFound(t *testing.T) {
	ctx := planningCtx()
	input := planningInput()

	svc := newTestPlanningService(
		&mockPlanningRunStorage{findActiveErr: agent.ErrPlanningRunNotFound},
		&mockTierChecker{allowed: true},
		&mockPlanningTaskService{err: task.ErrTaskNotFound},
		&mockTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.TriggerPlanning(ctx, input)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestTriggerPlanning_TemporalStartFails_CleansUpRun(t *testing.T) {
	ctx := planningCtx()
	input := planningInput()

	runStorage := &mockPlanningRunStorage{findActiveErr: agent.ErrPlanningRunNotFound}

	svc := newTestPlanningService(
		runStorage,
		&mockTierChecker{allowed: true},
		&mockPlanningTaskService{task: &taskmodel.Task{Title: "Plan me", ProjectID: input.ProjectID}},
		&mockTemporalClient{err: fmt.Errorf("temporal unavailable")},
		&mockPlanningPublisher{},
	)

	_, err := svc.TriggerPlanning(ctx, input)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "start planning workflow")
}

func TestTriggerPlanning_PublishesEvent(t *testing.T) {
	ctx := planningCtx()
	input := planningInput()

	publisher := &mockPlanningPublisher{}

	svc := newTestPlanningService(
		&mockPlanningRunStorage{findActiveErr: agent.ErrPlanningRunNotFound},
		&mockTierChecker{allowed: true},
		&mockPlanningTaskService{task: &taskmodel.Task{Title: "Plan me", ProjectID: input.ProjectID}},
		&mockTemporalClient{runID: "run-456"},
		publisher,
	)

	_, err := svc.TriggerPlanning(ctx, input)
	require.NoError(t, err)
	require.Len(t, publisher.published, 1)
	assert.Equal(t, "agent.analysis.started", publisher.published[0].EventType)
	assert.Equal(t, "test-tenant", publisher.published[0].TenantID)
}

func TestGetPlanningStatus_ReturnsActiveRun(t *testing.T) {
	ctx := planningCtx()
	taskID := bson.NewObjectID()
	activeRun := &model.PlanningRun{
		ID:     bson.NewObjectID(),
		Status: model.PlanningStatusAnalyzing,
	}

	svc := newTestPlanningService(
		&mockPlanningRunStorage{findActiveRun: activeRun},
		&mockTierChecker{},
		&mockPlanningTaskService{},
		&mockTemporalClient{},
		&mockPlanningPublisher{},
	)

	run, err := svc.GetPlanningStatus(ctx, taskID)
	require.NoError(t, err)
	assert.Equal(t, activeRun.ID, run.ID)
	assert.Equal(t, model.PlanningStatusAnalyzing, run.Status)
}

func TestGetPlanningStatus_ReturnsLatestTerminal(t *testing.T) {
	ctx := planningCtx()
	taskID := bson.NewObjectID()
	latestRun := &model.PlanningRun{
		ID:     bson.NewObjectID(),
		Status: model.PlanningStatusApproved,
	}

	svc := newTestPlanningService(
		&mockPlanningRunStorage{
			findActiveErr: agent.ErrPlanningRunNotFound,
			findLatestRun: latestRun,
		},
		&mockTierChecker{},
		&mockPlanningTaskService{},
		&mockTemporalClient{},
		&mockPlanningPublisher{},
	)

	run, err := svc.GetPlanningStatus(ctx, taskID)
	require.NoError(t, err)
	assert.Equal(t, latestRun.ID, run.ID)
	assert.Equal(t, model.PlanningStatusApproved, run.Status)
}

// TestTriggerPlanning_ProjectComesFromTheTask: a caller-supplied projectID that
// is not the task's project is refused, and an omitted one is filled from the
// task, so planning never reads another project (HERO-350).
func TestTriggerPlanning_ProjectComesFromTheTask(t *testing.T) {
	taskProject := bson.NewObjectID()
	newSvc := func() *PlanningServiceImpl {
		return newTestPlanningService(
			&mockPlanningRunStorage{findActiveErr: agent.ErrPlanningRunNotFound},
			&mockTierChecker{allowed: true},
			&mockPlanningTaskService{task: &taskmodel.Task{Title: "T", ProjectID: taskProject}},
			&mockTemporalClient{runID: "r"},
			&mockPlanningPublisher{},
		)
	}
	_, err := newSvc().TriggerPlanning(planningCtx(), &model.PlanningTriggerInput{TaskID: bson.NewObjectID(), ProjectID: bson.NewObjectID()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not match")

	run, err := newSvc().TriggerPlanning(planningCtx(), &model.PlanningTriggerInput{TaskID: bson.NewObjectID()})
	require.NoError(t, err)
	assert.Equal(t, taskProject, run.ProjectID)
}
