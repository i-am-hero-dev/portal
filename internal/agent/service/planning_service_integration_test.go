//go:build integration

package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	temporalmocks "go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	agentmocks "iamhero.dev/internal/agent/mocks"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/service"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// PlanningServiceIntegrationSuite tests the planning service with all its
// collaborators mocked; the queries of the runs are tested in agent/storage.
type PlanningServiceIntegrationSuite struct {
	suite.Suite
	runs      *agentmocks.PlanningRunStorage
	tier      *agentmocks.TierChecker
	tasks     *taskmocks.Service
	temporal  *temporalmocks.Client
	publisher *eventmocks.Publisher
	svc       agent.PlanningService
	published []*eventmodel.Event
	created   []model.PlanningRun
	taskID    bson.ObjectID
	projectID bson.ObjectID
}

func (s *PlanningServiceIntegrationSuite) SetupTest() {
	s.runs = agentmocks.NewPlanningRunStorage(s.T())
	s.tier = agentmocks.NewTierChecker(s.T())
	s.tasks = taskmocks.NewService(s.T())
	s.temporal = temporalmocks.NewClient(s.T())
	s.publisher = eventmocks.NewPublisher(s.T())
	s.published, s.created = nil, nil
	s.taskID, s.projectID = bson.NewObjectID(), bson.NewObjectID()

	svc, err := service.NewPlanningService(service.PlanningConfig{
		RunStorage:     s.runs,
		TierChecker:    s.tier,
		TaskService:    s.tasks,
		TemporalClient: s.temporal,
		Publisher:      s.publisher,
		Logger:         zap.NewNop(),
	})
	s.Require().NoError(err)
	s.svc = svc
}

func TestPlanningServiceIntegrationSuite(t *testing.T) {
	suite.Run(t, new(PlanningServiceIntegrationSuite))
}

func of(tenantID string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == tenantID })
}

// starts states one trigger of the tenant that finds no active run.
func (s *PlanningServiceIntegrationSuite) starts(tenantID string, runID bson.ObjectID) {
	s.tier.EXPECT().CanUsePlanning(of(tenantID)).Return(true, nil).Once()
	s.tasks.EXPECT().GetByID(of(tenantID), s.taskID.Hex()).
		Return(&taskmodel.Task{ID: s.taskID, ProjectID: s.projectID, Title: "Test"}, nil).Once()
	s.runs.EXPECT().FindActiveByTaskID(of(tenantID), s.taskID).Return(nil, agent.ErrPlanningRunNotFound).Once()
	s.runs.EXPECT().Create(of(tenantID), mock.Anything).Run(func(_ context.Context, run *model.PlanningRun) {
		s.created = append(s.created, *run)
		run.ID = runID
	}).Return(nil).Once()
	s.temporal.On("ExecuteWorkflow", of(tenantID), mock.Anything, mock.Anything, mock.Anything).
		Return(&temporalmocks.WorkflowRun{}, nil).Once()
	s.runs.EXPECT().UpdateWorkflowID(of(tenantID), runID, mock.Anything).Return(nil).Once()
	s.publisher.EXPECT().Publish(of(tenantID), mock.Anything).Run(func(_ context.Context, e *eventmodel.Event) {
		s.published = append(s.published, e)
	}).Return(nil).Once()
}

func (s *PlanningServiceIntegrationSuite) trigger(ctx context.Context) (*model.PlanningRun, error) {
	return s.svc.TriggerPlanning(ctx, &model.PlanningTriggerInput{TaskID: s.taskID, ProjectID: s.projectID})
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_CreatesRunInMongoDB() {
	ctx := tenant.Set(context.Background(), "tenant-e2e")
	s.starts("tenant-e2e", bson.NewObjectID())

	run, err := s.trigger(ctx)
	s.Require().NoError(err)
	s.False(run.ID.IsZero())
	s.Equal(model.PlanningStatusQueued, run.Status)

	// What was handed to the storage.
	s.Require().Len(s.created, 1)
	s.Equal(s.taskID, s.created[0].TaskID)
	s.Equal(s.projectID, s.created[0].ProjectID)
	s.Equal(model.PlanningStatusQueued, s.created[0].Status)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_FreeTier_BlocksPlanning() {
	ctx := tenant.Set(context.Background(), "tenant-free")
	// Nothing else is expected: no run, workflow or event.
	s.tier.EXPECT().CanUsePlanning(of("tenant-free")).Return(false, nil).Once()

	_, err := s.trigger(ctx)
	s.ErrorIs(err, agent.ErrPlanningForbidden)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_ActiveRun_ReturnsConflict() {
	ctx := tenant.Set(context.Background(), "tenant-conflict")
	s.starts("tenant-conflict", bson.NewObjectID())

	// First trigger succeeds.
	_, err := s.trigger(ctx)
	s.Require().NoError(err)

	// Second trigger conflicts — active run exists.
	s.tier.EXPECT().CanUsePlanning(of("tenant-conflict")).Return(true, nil).Once()
	s.tasks.EXPECT().GetByID(of("tenant-conflict"), s.taskID.Hex()).
		Return(&taskmodel.Task{ID: s.taskID, ProjectID: s.projectID}, nil).Once()
	s.runs.EXPECT().FindActiveByTaskID(of("tenant-conflict"), s.taskID).
		Return(&model.PlanningRun{TaskID: s.taskID, Status: model.PlanningStatusQueued}, nil).Once()
	_, err = s.trigger(ctx)
	s.ErrorIs(err, agent.ErrPlanningAlreadyActive)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_TenantIsolation() {
	// Each tenant's reads and writes run under its own context.
	for _, id := range []string{"tenant-iso-a", "tenant-iso-b"} {
		s.starts(id, bson.NewObjectID())
		_, err := s.trigger(tenant.Set(context.Background(), id))
		s.Require().NoError(err)
	}
	s.Require().Len(s.created, 2)
	s.Equal("tenant-iso-a", s.created[0].TenantID)
	s.Equal("tenant-iso-b", s.created[1].TenantID)
}

func (s *PlanningServiceIntegrationSuite) TestTriggerPlanning_E2E_PublishesEvent() {
	ctx := tenant.Set(context.Background(), "tenant-event")
	s.starts("tenant-event", bson.NewObjectID())

	_, err := s.trigger(ctx)
	s.Require().NoError(err)
	s.Require().Len(s.published, 1)
	s.Equal("agent.analysis.started", s.published[0].EventType)
	s.Equal("tenant-event", s.published[0].TenantID)
}

func (s *PlanningServiceIntegrationSuite) TestGetPlanningStatus_E2E_ReturnsLatest() {
	ctx := tenant.Set(context.Background(), "tenant-latest")
	id := bson.NewObjectID()
	s.starts("tenant-latest", id)

	run, err := s.trigger(ctx)
	s.Require().NoError(err)

	s.runs.EXPECT().FindActiveByTaskID(of("tenant-latest"), s.taskID).Return(&model.PlanningRun{ID: id}, nil).Once()
	found, err := s.svc.GetPlanningStatus(ctx, s.taskID)
	s.Require().NoError(err)
	s.Equal(run.ID, found.ID)
}
