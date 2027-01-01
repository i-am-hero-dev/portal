package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// --- Planning test doubles ---

// mockPlanningRunStorage is a test double for agent.PlanningRunStorage.
type mockPlanningRunStorage struct {
	createErr        error
	findByIDRun      *model.PlanningRun
	findByIDErr      error
	findActiveRun    *model.PlanningRun
	findActiveErr    error
	findLatestRun    *model.PlanningRun
	findLatestErr    error
	updateStatusErr  error
	updateWfIDErr    error
	updateStatusWErr error
	setCompletedErr  error
	createdRun       *model.PlanningRun // captures what was passed to Create
}

func (m *mockPlanningRunStorage) Create(_ context.Context, run *model.PlanningRun) error {
	if m.createErr != nil {
		return m.createErr
	}
	run.ID = bson.NewObjectID()
	m.createdRun = run
	return nil
}

func (m *mockPlanningRunStorage) FindByID(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return m.findByIDRun, m.findByIDErr
}

func (m *mockPlanningRunStorage) FindActiveByTaskID(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return m.findActiveRun, m.findActiveErr
}

func (m *mockPlanningRunStorage) FindLatestByTaskID(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return m.findLatestRun, m.findLatestErr
}

func (m *mockPlanningRunStorage) UpdateStatus(_ context.Context, _ bson.ObjectID, _ model.PlanningStatus) error {
	return m.updateStatusErr
}

func (m *mockPlanningRunStorage) UpdateWorkflowID(_ context.Context, _ bson.ObjectID, _ string) error {
	return m.updateWfIDErr
}

func (m *mockPlanningRunStorage) UpdateStatusWithError(_ context.Context, _ bson.ObjectID, _ model.PlanningStatus, _ string) error {
	return m.updateStatusWErr
}

func (m *mockPlanningRunStorage) SetCompleted(_ context.Context, _ bson.ObjectID, _ model.PlanningStatus, _ int) error {
	return m.setCompletedErr
}

func (m *mockPlanningRunStorage) EnsureIndexes(_ context.Context) error { return nil }

// mockTierChecker is a test double for agent.TierChecker.
type mockTierChecker struct {
	allowed bool
	err     error
}

func (m *mockTierChecker) CanUsePlanning(_ context.Context) (bool, error) {
	return m.allowed, m.err
}

// mockPlanningTaskService is a test double for task.Service.
type mockPlanningTaskService struct {
	task *taskmodel.Task
	err  error
}

func (m *mockPlanningTaskService) Create(_ context.Context, _ *task.CreateInput) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) GetByID(_ context.Context, _ string) (*taskmodel.Task, error) {
	return m.task, m.err
}

func (m *mockPlanningTaskService) GetByKey(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) List(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) ListSubtasks(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) Update(_ context.Context, _ string, _ *task.UpdateInput) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) ReorderSubtask(_ context.Context, _ string, _ int) error {
	return nil
}

func (m *mockPlanningTaskService) Delete(_ context.Context, _ string) error { return nil }

func (m *mockPlanningTaskService) AddReference(_ context.Context, _, _, _ string) (*taskmodel.Reference, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) RemoveReference(_ context.Context, _, _ string) error { return nil }

// mockTemporalClient is a minimal test double for client.Client.
type mockTemporalClient struct {
	client.Client
	runID string
	err   error
}

func (m *mockTemporalClient) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ interface{}, _ ...interface{}) (client.WorkflowRun, error) { //nolint:gocritic // must match client.Client interface
	if m.err != nil {
		return nil, m.err
	}
	return &mockWorkflowRun{runID: m.runID}, nil
}

// mockWorkflowRun is a minimal test double for client.WorkflowRun.
type mockWorkflowRun struct {
	client.WorkflowRun
	runID string
}

func (m *mockWorkflowRun) GetID() string    { return "test-workflow-id" }
func (m *mockWorkflowRun) GetRunID() string { return m.runID }

// mockPlanningPublisher is a test double for event.Publisher.
type mockPlanningPublisher struct {
	published []*eventmodel.Event
	err       error
}

func (m *mockPlanningPublisher) Publish(_ context.Context, evt *eventmodel.Event) error {
	m.published = append(m.published, evt)
	return m.err
}

func (m *mockPlanningPublisher) Close() error { return nil }

// newTestPlanningService creates a PlanningServiceImpl with test doubles.
func newTestPlanningService(
	runStorage *mockPlanningRunStorage,
	tierChecker *mockTierChecker,
	taskSvc *mockPlanningTaskService,
	temporalClient *mockTemporalClient,
	publisher *mockPlanningPublisher,
) *PlanningServiceImpl {
	return &PlanningServiceImpl{
		runStorage:     runStorage,
		tierChecker:    tierChecker,
		taskSvc:        taskSvc,
		temporalClient: temporalClient,
		publisher:      publisher,
		log:            zap.NewNop(),
	}
}

func (m *mockPlanningTaskService) SetTag(_ context.Context, _, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) RemoveTag(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) DescriptionHistory(_ context.Context, _ string) ([]*taskmodel.DescriptionChange, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) WorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) SubtaskCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockPlanningTaskService) ProjectStepCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockPlanningTaskService) Claim(_ context.Context, _ string, _ time.Duration) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) ClaimWaiting(_ context.Context, _ string, _ time.Duration, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) Release(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockPlanningTaskService) RenewClaimFromSession(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (m *mockPlanningTaskService) ReleaseHeldBy(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}
