//go:build integration

package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/service"
	"iamhero.dev/internal/agent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// PlanningServiceIntegrationSuite tests the full planning service stack
// against a real MongoDB instance via dockertest.
type PlanningServiceIntegrationSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	runStorage     *storage.PlanningRunMongoStorage
	svc            agent.PlanningService
	publisher      *planningIntegPublisher
	taskID         bson.ObjectID
	projectID      bson.ObjectID
}

func (s *PlanningServiceIntegrationSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_planning_svc")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.runStorage = storage.NewPlanningRunMongoStorage(ses, zap.NewNop())
	err = s.runStorage.EnsureIndexes(context.Background())
	s.Require().NoError(err)

	s.taskID = bson.NewObjectID()
	s.projectID = bson.NewObjectID()
	s.publisher = &planningIntegPublisher{}

	svc, err := service.NewPlanningService(service.PlanningConfig{
		RunStorage:     s.runStorage,
		TierChecker:    &integrationTierChecker{allowed: true},
		TaskService:    &integrationTaskSvc{task: &taskmodel.Task{ID: s.taskID, ProjectID: s.projectID, Title: "Test"}},
		TemporalClient: &integrationTemporalClient{runID: "int-run-123"},
		Publisher:      s.publisher,
		Logger:         zap.NewNop(),
	})
	s.Require().NoError(err)
	s.svc = svc
}

func (s *PlanningServiceIntegrationSuite) TearDownSuite() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if s.ses != nil {
		_ = s.ses.Client().Disconnect(ctx)
	}
	if s.mongoContainer != nil {
		_ = s.mongoContainer.Stop()
	}
}

func (s *PlanningServiceIntegrationSuite) TearDownTest() {
	_, err := s.ses.Collection("planning_runs").DeleteMany(context.Background(), bson.D{})
	s.NoError(err)
	s.publisher.published = nil
}

func TestPlanningServiceIntegrationSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(PlanningServiceIntegrationSuite))
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_CreatesRunInMongoDB() {
	ctx := tenant.Set(context.Background(), "tenant-e2e")

	run, err := s.svc.TriggerPlanning(ctx, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.Require().NoError(err)
	s.False(run.ID.IsZero())
	s.Equal(model.PlanningStatusQueued, run.Status)

	// Verify persisted in MongoDB.
	found, err := s.runStorage.FindByID(ctx, run.ID)
	s.Require().NoError(err)
	s.Equal(s.taskID, found.TaskID)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_FreeTier_BlocksPlanning() {
	ctx := tenant.Set(context.Background(), "tenant-free")

	freeSvc, err := service.NewPlanningService(service.PlanningConfig{
		RunStorage:     s.runStorage,
		TierChecker:    &integrationTierChecker{allowed: false},
		TaskService:    &integrationTaskSvc{task: &taskmodel.Task{}},
		TemporalClient: &integrationTemporalClient{},
		Publisher:      s.publisher,
		Logger:         zap.NewNop(),
	})
	s.Require().NoError(err)

	_, err = freeSvc.TriggerPlanning(ctx, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.ErrorIs(err, agent.ErrPlanningForbidden)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_ActiveRun_ReturnsConflict() {
	ctx := tenant.Set(context.Background(), "tenant-conflict")

	// First trigger succeeds.
	_, err := s.svc.TriggerPlanning(ctx, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.Require().NoError(err)

	// Second trigger conflicts — active run exists.
	_, err = s.svc.TriggerPlanning(ctx, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.ErrorIs(err, agent.ErrPlanningAlreadyActive)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_TenantIsolation() {
	ctxA := tenant.Set(context.Background(), "tenant-iso-a")
	ctxB := tenant.Set(context.Background(), "tenant-iso-b")

	// Tenant A triggers planning.
	_, err := s.svc.TriggerPlanning(ctxA, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.Require().NoError(err)

	// Tenant B should also be able to trigger planning for same task ID
	// (tenant isolation means they don't see each other's runs).
	_, err = s.svc.TriggerPlanning(ctxB, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.Require().NoError(err)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_PublishesEvent() {
	ctx := tenant.Set(context.Background(), "tenant-event")

	_, err := s.svc.TriggerPlanning(ctx, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.Require().NoError(err)
	s.Require().Len(s.publisher.published, 1)
	s.Equal("agent.analysis.started", s.publisher.published[0].EventType)
}

func (s *PlanningServiceIntegrationSuite) TestGetPlanningStatus_E2E_ReturnsLatest() {
	ctx := tenant.Set(context.Background(), "tenant-latest")

	run, err := s.svc.TriggerPlanning(ctx, &model.PlanningTriggerInput{
		TaskID:    s.taskID,
		ProjectID: s.projectID,
	})
	s.Require().NoError(err)

	found, err := s.svc.GetPlanningStatus(ctx, s.taskID)
	s.Require().NoError(err)
	s.Equal(run.ID, found.ID)
}

// Integration test doubles are defined in planning_integration_doubles_test.go.
