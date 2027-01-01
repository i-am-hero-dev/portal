package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	eventmodel "iamhero.dev/internal/event/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// mockStaleTaskStorage implements task.Storage for stale detection tests.
type mockStaleTaskStorage struct {
	findStaleByStatusFn  func(ctx context.Context, projectID bson.ObjectID, status string, olderThan time.Time) ([]*taskmodel.Task, error)
	markStaleFn          func(ctx context.Context, taskID bson.ObjectID, staleAt time.Time, days int) error
	clearStaleFn         func(ctx context.Context, taskID bson.ObjectID) error
	findStaleByProjectFn func(ctx context.Context, projectID bson.ObjectID) ([]*taskmodel.Task, error)
	findByIDFn           func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	updateFn             func(ctx context.Context, t *taskmodel.Task) error
}

func (m *mockStaleTaskStorage) FindStaleByStatus(ctx context.Context, pid bson.ObjectID, status string, olderThan time.Time) ([]*taskmodel.Task, error) {
	if m.findStaleByStatusFn != nil {
		return m.findStaleByStatusFn(ctx, pid, status, olderThan)
	}
	return nil, nil
}

func (m *mockStaleTaskStorage) MarkStale(ctx context.Context, tid bson.ObjectID, staleAt time.Time, days int) error {
	if m.markStaleFn != nil {
		return m.markStaleFn(ctx, tid, staleAt, days)
	}
	return nil
}

func (m *mockStaleTaskStorage) ClearStale(ctx context.Context, tid bson.ObjectID) error {
	if m.clearStaleFn != nil {
		return m.clearStaleFn(ctx, tid)
	}
	return nil
}

func (m *mockStaleTaskStorage) FindStaleByProject(ctx context.Context, pid bson.ObjectID) ([]*taskmodel.Task, error) {
	if m.findStaleByProjectFn != nil {
		return m.findStaleByProjectFn(ctx, pid)
	}
	return nil, nil
}

func (m *mockStaleTaskStorage) FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	if m.findByIDFn != nil {
		return m.findByIDFn(ctx, id)
	}
	return nil, task.ErrTaskNotFound
}

func (m *mockStaleTaskStorage) Update(ctx context.Context, t *taskmodel.Task) error {
	if m.updateFn != nil {
		return m.updateFn(ctx, t)
	}
	return nil
}

// Stub methods for task.Storage interface compliance.
func (m *mockStaleTaskStorage) Create(_ context.Context, _ *taskmodel.Task) error { return nil }

func (m *mockStaleTaskStorage) FindByKey(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStaleTaskStorage) FindByProjectID(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStaleTaskStorage) FindByParentID(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStaleTaskStorage) CountByParentAndStatus(_ context.Context, _ bson.ObjectID, _ string) (int64, error) {
	return 0, nil
}
func (m *mockStaleTaskStorage) SoftDelete(_ context.Context, _ bson.ObjectID) error      { return nil }
func (m *mockStaleTaskStorage) SoftDeleteByProject(context.Context, bson.ObjectID) error { return nil }
func (m *mockStaleTaskStorage) NextNumber(_ context.Context, _ bson.ObjectID) (int64, error) {
	return 0, nil
}

func (m *mockStaleTaskStorage) AddReference(_ context.Context, _ bson.ObjectID, _ *taskmodel.Reference) error {
	return nil
}

func (m *mockStaleTaskStorage) RemoveReference(_ context.Context, _ bson.ObjectID, _ string) error {
	return nil
}

func (m *mockStaleTaskStorage) FindCompletedSince(_ context.Context, _ bson.ObjectID, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStaleTaskStorage) FindCreatedSince(_ context.Context, _ bson.ObjectID, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStaleTaskStorage) EnsureIndexes(_ context.Context) error         { return nil }
func (m *mockStaleTaskStorage) EnsureRecoveryIndexes(_ context.Context) error { return nil }

var _ task.Storage = (*mockStaleTaskStorage)(nil)

// mockStaleProjectStorage implements project.Storage for stale detection tests.
type mockStaleProjectStorage struct {
	listAllFn func(ctx context.Context) ([]*projectmodel.Project, error)
}

func (*mockStaleProjectStorage) UsedKeys(context.Context, []string) (map[string]bool, error) {
	return nil, nil
}

func (m *mockStaleProjectStorage) ListAllProjects(ctx context.Context) ([]*projectmodel.Project, error) {
	if m.listAllFn != nil {
		return m.listAllFn(ctx)
	}
	return nil, nil
}

func (m *mockStaleProjectStorage) Create(_ context.Context, _ *projectmodel.Project) error {
	return nil
}

func (m *mockStaleProjectStorage) FindByID(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
	return nil, nil
}

func (m *mockStaleProjectStorage) FindByTenant(_ context.Context) ([]*projectmodel.Project, error) {
	return nil, nil
}

func (m *mockStaleProjectStorage) Update(_ context.Context, _, _ *projectmodel.Project) error {
	return nil
}
func (m *mockStaleProjectStorage) SoftDelete(_ context.Context, _ bson.ObjectID) error { return nil }
func (m *mockStaleProjectStorage) CountByTenant(_ context.Context) (int64, error)      { return 0, nil }
func (m *mockStaleProjectStorage) EnsureIndexes(_ context.Context) error               { return nil }

// mockStaleActionSvc implements agent.Service.
type mockStaleActionSvc struct {
	started   []*agent.StartInput
	completed []*agent.CompleteInput
}

func (m *mockStaleActionSvc) StartAction(_ context.Context, input *agent.StartInput) (*model.AgentAction, error) {
	m.started = append(m.started, input)
	return &model.AgentAction{ID: bson.NewObjectID()}, nil
}

func (m *mockStaleActionSvc) CompleteAction(_ context.Context, input *agent.CompleteInput) (*model.AgentAction, error) {
	m.completed = append(m.completed, input)
	return &model.AgentAction{}, nil
}

func (m *mockStaleActionSvc) RecordDecision(_ context.Context, _ *agent.DecisionInput) (*model.AgentAction, error) {
	return nil, nil
}

func (m *mockStaleActionSvc) GetMetrics(_ context.Context, _ string) (*model.ActionMetrics, error) {
	return nil, nil
}

// mockStalePublisher implements event.Publisher.
type mockStalePublisher struct {
	events []*eventmodel.Event
}

func (m *mockStalePublisher) Publish(_ context.Context, evt *eventmodel.Event) error {
	m.events = append(m.events, evt)
	return nil
}

func (m *mockStalePublisher) Close() error { return nil }

func newTestStaleSvc(
	taskStorage *mockStaleTaskStorage,
	projectStorage *mockStaleProjectStorage,
) (*StaleDetectionServiceImpl, *mockStaleActionSvc, *mockStalePublisher) {
	actionSvc := &mockStaleActionSvc{}
	pub := &mockStalePublisher{}
	svc := NewStaleDetectionService(StaleDetectionConfig{
		TaskStorage:    taskStorage,
		ProjectStorage: projectStorage,
		ActionService:  actionSvc,
		Publisher:      pub,
		Logger:         zap.NewNop(),
	})
	return svc, actionSvc, pub
}

func (m *mockStaleTaskStorage) SetTag(_ context.Context, _ bson.ObjectID, _ taskmodel.TagPair, _, _ string) error {
	return nil
}

func (m *mockStaleTaskStorage) RemoveTag(_ context.Context, _ bson.ObjectID, _ taskmodel.TagPair, _, _ string) error {
	return nil
}

func (m *mockStaleTaskStorage) FindWorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStaleTaskStorage) CountSubtasks(_ context.Context, _ []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockStaleTaskStorage) CountProjectSteps(_ context.Context, _ []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockStaleTaskStorage) SetClaim(_ context.Context, _ bson.ObjectID, _ *taskmodel.Claim, _ time.Time) (bool, error) {
	return true, nil
}

func (m *mockStaleTaskStorage) ClearClaim(_ context.Context, _ bson.ObjectID, _, _ string, _ bool) error {
	return nil
}

func (m *mockStaleTaskStorage) RenewClaim(_ context.Context, _ bson.ObjectID, _, _ time.Time) (bool, error) {
	return false, nil
}

func (m *mockStaleTaskStorage) AppendClaimEvent(_ context.Context, _ bson.ObjectID, _ taskmodel.ClaimEvent) error {
	return nil
}

func (m *mockStaleTaskStorage) AddLink(_ context.Context, _ bson.ObjectID, _ taskmodel.Link, _ taskmodel.LinkChange) error {
	return nil
}

func (m *mockStaleTaskStorage) RemoveLink(_ context.Context, _ bson.ObjectID, _ string, _ taskmodel.LinkChange) error {
	return nil
}

func (m *mockStaleTaskStorage) ClearClaimExact(_ context.Context, _ bson.ObjectID, _ string, _ time.Time) error {
	return nil
}
