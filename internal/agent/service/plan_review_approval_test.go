// Package service — plan_review_approval_test.go contains unit tests for
// ApprovePlan of PlanReviewServiceImpl. RejectPlan tests live in
// plan_review_reject_test.go.
package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// --- mockApprovalTaskService ---

// mockApprovalTaskService tracks Create and Update calls for approval tests.
// Each Create call returns a new task with an incremented key.
type mockApprovalTaskService struct {
	mockPlanningTaskService
	createInputs []*task.CreateInput
	createErr    error
	createErrAt  int // fail on Nth call (1-based), 0 = never
	updateInputs []*task.UpdateInput
	updateErr    error
	keyCounter   int
}

func (m *mockApprovalTaskService) Create(_ context.Context, input *task.CreateInput) (*taskmodel.Task, error) {
	m.createInputs = append(m.createInputs, input)
	if m.createErrAt > 0 && len(m.createInputs) == m.createErrAt {
		return nil, m.createErr
	}
	m.keyCounter++
	return &taskmodel.Task{
		ID:  bson.NewObjectID(),
		Key: fmt.Sprintf("PROJ-%d", m.keyCounter),
	}, nil
}

func (m *mockApprovalTaskService) Update(_ context.Context, _ string, input *task.UpdateInput) (*taskmodel.Task, error) {
	m.updateInputs = append(m.updateInputs, input)
	return &taskmodel.Task{}, m.updateErr
}

// newApprovalReviewService builds a PlanReviewServiceImpl wired with the
// approval-specific task service mock.
func newApprovalReviewService(
	planStorage *mockPlanStorage,
	runStorage *mockPlanningRunStorage,
	taskSvc *mockApprovalTaskService,
	temporalClient *mockReviewTemporalClient,
	publisher *mockPlanningPublisher,
) *PlanReviewServiceImpl {
	return &PlanReviewServiceImpl{
		planStorage:    planStorage,
		runStorage:     runStorage,
		taskSvc:        taskSvc,
		temporalClient: temporalClient,
		publisher:      publisher,
		log:            zap.NewNop(),
	}
}

// --- ApprovePlan tests ---

func TestApprovePlan_HappyPath_CreatesTasksInOrder(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-approve")
	parent := testParentTask()
	plan := testStoredPlan(run.ID, parent.ID, twoSubtasks())

	taskSvc := &mockApprovalTaskService{
		mockPlanningTaskService: mockPlanningTaskService{task: parent},
	}

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		taskSvc,
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	result, err := svc.ApprovePlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
	assert.Equal(t, parent.Key, result.ParentTaskKey)
	assert.Equal(t, 2, result.SubtaskCount)
	assert.Len(t, result.CreatedTaskKeys, 2)
	// Verify tasks were created with correct titles.
	require.Len(t, taskSvc.createInputs, 2)
	assert.Equal(t, "First", taskSvc.createInputs[0].Title)
	assert.Equal(t, "Second", taskSvc.createInputs[1].Title)
}

func TestApprovePlan_NotAwaitingApproval_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAnalyzing, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.ApprovePlan(ctx, plan.PlanningRunID)
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation))
	assert.Contains(t, err.Error(), "cannot be approved")
}

func TestApprovePlan_TaskCreationFails_SetsStatusFailed(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-fail")
	parent := testParentTask()
	plan := testStoredPlan(run.ID, parent.ID, twoSubtasks())

	taskSvc := &mockApprovalTaskService{
		mockPlanningTaskService: mockPlanningTaskService{task: parent},
		createErrAt:             2,
		createErr:               fmt.Errorf("db write failed"),
	}

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		taskSvc,
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.ApprovePlan(ctx, plan.PlanningRunID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create subtask")
	assert.Contains(t, err.Error(), "partial")
}

func TestApprovePlan_PublishesEvent(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-event")
	parent := testParentTask()
	plan := testStoredPlan(run.ID, parent.ID, twoSubtasks())

	publisher := &mockPlanningPublisher{}
	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{
			mockPlanningTaskService: mockPlanningTaskService{task: parent},
		},
		&mockReviewTemporalClient{},
		publisher,
	)

	_, err := svc.ApprovePlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
	require.Len(t, publisher.published, 1)
	assert.Equal(t, "task.plan.approved", publisher.published[0].EventType)
}

func TestApprovePlan_SendsTemporalSignal(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-signal-approve")
	parent := testParentTask()
	plan := testStoredPlan(run.ID, parent.ID, twoSubtasks())

	temporal := &mockReviewTemporalClient{}
	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{
			mockPlanningTaskService: mockPlanningTaskService{task: parent},
		},
		temporal,
		&mockPlanningPublisher{},
	)

	_, err := svc.ApprovePlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
	require.Len(t, temporal.signalCalls, 1)
	assert.Equal(t, "wf-signal-approve", temporal.signalCalls[0].workflowID)
	assert.True(t, temporal.signalCalls[0].approved)
}
