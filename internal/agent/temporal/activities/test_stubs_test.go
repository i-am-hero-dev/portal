package activities

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent/model"
)

// stubPlanningRunStorage provides default no-op implementations of
// agent.PlanningRunStorage. Test-specific mocks embed this and override
// only the methods they care about.
type stubPlanningRunStorage struct{}

func (s *stubPlanningRunStorage) Create(_ context.Context, _ *model.PlanningRun) error {
	return nil
}

func (s *stubPlanningRunStorage) FindByID(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return nil, nil
}

func (s *stubPlanningRunStorage) FindActiveByTaskID(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return nil, nil
}

func (s *stubPlanningRunStorage) FindLatestByTaskID(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return nil, nil
}

func (s *stubPlanningRunStorage) UpdateStatus(_ context.Context, _ bson.ObjectID, _ model.PlanningStatus) error {
	return nil
}

func (s *stubPlanningRunStorage) UpdateWorkflowID(_ context.Context, _ bson.ObjectID, _ string) error {
	return nil
}

func (s *stubPlanningRunStorage) UpdateStatusWithError(_ context.Context, _ bson.ObjectID, _ model.PlanningStatus, _ string) error {
	return nil
}

func (s *stubPlanningRunStorage) SetCompleted(_ context.Context, _ bson.ObjectID, _ model.PlanningStatus, _ int) error {
	return nil
}

func (s *stubPlanningRunStorage) EnsureIndexes(_ context.Context) error { return nil }

// stubPlanStorage provides default no-op implementations of
// agent.PlanStorage. Test-specific mocks embed this and override
// only the methods they need.
type stubPlanStorage struct{}

func (s *stubPlanStorage) SavePlan(_ context.Context, _ *model.StoredPlan) error { return nil }

func (s *stubPlanStorage) FindByPlanningRunID(_ context.Context, _ bson.ObjectID) (*model.StoredPlan, error) {
	return nil, nil
}

func (s *stubPlanStorage) UpdatePlan(_ context.Context, _ bson.ObjectID, _ *model.GeneratedPlan) error {
	return nil
}

func (s *stubPlanStorage) DeleteByPlanningRunID(_ context.Context, _ bson.ObjectID) error {
	return nil
}

func (s *stubPlanStorage) EnsureIndexes(_ context.Context) error { return nil }
