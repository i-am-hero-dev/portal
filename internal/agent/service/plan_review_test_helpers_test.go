// Package service — plan_review_test_helpers_test.go provides test doubles and
// builder helpers for PlanReviewService unit tests. Follows the same mock
// pattern as planning_test_helpers_test.go.
package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// --- Mock: PlanStorage ---

// mockPlanStorage is a test double for agent.PlanStorage.
type mockPlanStorage struct {
	savedPlan     *model.StoredPlan
	findPlan      *model.StoredPlan
	findErr       error
	updatePlanErr error
	deleteErr     error
	updatedPlan   *model.GeneratedPlan // captures the plan passed to UpdatePlan
}

func (m *mockPlanStorage) SavePlan(_ context.Context, plan *model.StoredPlan) error {
	m.savedPlan = plan
	return nil
}

func (m *mockPlanStorage) FindByPlanningRunID(_ context.Context, _ bson.ObjectID) (*model.StoredPlan, error) {
	return m.findPlan, m.findErr
}

func (m *mockPlanStorage) UpdatePlan(_ context.Context, _ bson.ObjectID, plan *model.GeneratedPlan) error {
	m.updatedPlan = plan
	return m.updatePlanErr
}

func (m *mockPlanStorage) DeleteByPlanningRunID(_ context.Context, _ bson.ObjectID) error {
	return m.deleteErr
}

func (m *mockPlanStorage) EnsureIndexes(_ context.Context) error { return nil }

// --- Mock: enhanced task service for plan review ---

// mockReviewTaskService extends mockPlanningTaskService with Create/Update
// tracking needed for approval tests.
type mockReviewTaskService struct {
	mockPlanningTaskService
	createCalls  []string // tracks titles of created tasks
	createdTasks []*taskmodel.Task
	createErr    error
	createErrAt  int // fail at Nth create (0 = never fail from this)
	updateCalls  int
	updateErr    error
	nextTaskID   int
}

// --- Mock: temporal client with SignalWorkflow ---

// mockReviewTemporalClient captures SignalWorkflow calls for approval tests.
type mockReviewTemporalClient struct {
	mockTemporalClient
	signalCalls []signalCall
	signalErr   error
}

type signalCall struct {
	workflowID string
	signalName string
	approved   bool
}

func (m *mockReviewTemporalClient) SignalWorkflow(_ context.Context, workflowID, _ string, signalName string, arg interface{}) error {
	signal, _ := arg.(PlanApprovalSignal)
	m.signalCalls = append(m.signalCalls, signalCall{
		workflowID: workflowID,
		signalName: signalName,
		approved:   signal.Approved,
	})
	return m.signalErr
}

// --- Helper: assert errx kind ---

// requireErrxKind asserts that err is an errx.Error with the expected kind.
func requireErrxKind(err error, kind errx.Kind) bool {
	var domainErr *errx.Error
	if !errors.As(err, &domainErr) {
		return false
	}
	return domainErr.Kind() == kind
}

// --- Builder helpers ---

func reviewCtx() context.Context {
	return tenant.Set(context.Background(), "test-tenant")
}

// testStoredPlan creates a StoredPlan with n subtasks for testing.
func testStoredPlan(runID, taskID bson.ObjectID, subtasks []model.PlanSubtask) *model.StoredPlan {
	return &model.StoredPlan{
		ID:            bson.NewObjectID(),
		TenantID:      "test-tenant",
		TaskID:        taskID,
		PlanningRunID: runID,
		Plan: model.GeneratedPlan{
			TaskID:       taskID.Hex(),
			SubtaskCount: len(subtasks),
			Subtasks:     subtasks,
			GeneratedAt:  utc.Now(),
		},
		CreatedAt: utc.Now(),
		UpdatedAt: utc.Now(),
	}
}

// testRun creates a PlanningRun with the given status and workflowID.
func testRun(status model.PlanningStatus, workflowID string) *model.PlanningRun {
	return &model.PlanningRun{
		ID:         bson.NewObjectID(),
		TenantID:   "test-tenant",
		ProjectID:  bson.NewObjectID(),
		TaskID:     bson.NewObjectID(),
		WorkflowID: workflowID,
		Status:     status,
		CreatedAt:  utc.Now(),
		UpdatedAt:  utc.Now(),
	}
}

// twoSubtasks returns a minimal valid subtask slice with two items.
func twoSubtasks() []model.PlanSubtask {
	return []model.PlanSubtask{
		{Order: 1, Title: "First", Complexity: model.ComplexityLow},
		{Order: 2, Title: "Second", Complexity: model.ComplexityMedium, DependsOn: []int{1}},
	}
}

// threeSubtasks returns three subtasks with a linear dependency chain.
func threeSubtasks() []model.PlanSubtask {
	return []model.PlanSubtask{
		{Order: 1, Title: "First", Complexity: model.ComplexityLow},
		{Order: 2, Title: "Second", Complexity: model.ComplexityMedium, DependsOn: []int{1}},
		{Order: 3, Title: "Third", Complexity: model.ComplexityHigh, DependsOn: []int{2}},
	}
}

// testParentTask creates a taskmodel.Task for parent task lookups.
func testParentTask() *taskmodel.Task {
	return &taskmodel.Task{
		ID:        bson.NewObjectID(),
		TenantID:  "test-tenant",
		ProjectID: bson.NewObjectID(),
		Key:       "PROJ-1",
		Title:     "Parent Task",
		Status:    "todo",
		Priority:  "medium",
	}
}

// newTestReviewService creates a PlanReviewServiceImpl with test doubles.
func newTestReviewService(
	planStorage *mockPlanStorage,
	runStorage *mockPlanningRunStorage,
	taskSvc *mockPlanningTaskService,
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
