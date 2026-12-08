//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// PlanningRunStorageSuite runs integration tests for PlanningRunMongoStorage.
type PlanningRunStorageSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	store          *storage.PlanningRunMongoStorage
	projectID      bson.ObjectID
	taskID         bson.ObjectID
}

func (s *PlanningRunStorageSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_planning_runs")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.store = storage.NewPlanningRunMongoStorage(ses, zap.NewNop())
	err = s.store.EnsureIndexes(context.Background())
	s.Require().NoError(err)

	s.projectID = bson.NewObjectID()
	s.taskID = bson.NewObjectID()
}

func (s *PlanningRunStorageSuite) TearDownSuite() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if s.ses != nil {
		_ = s.ses.Client().Disconnect(ctx)
	}
	if s.mongoContainer != nil {
		_ = s.mongoContainer.Stop()
	}
}

func (s *PlanningRunStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("planning_runs").DeleteMany(context.Background(), bson.D{})
	s.NoError(err)
}

func TestPlanningRunStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(PlanningRunStorageSuite))
}

func (s *PlanningRunStorageSuite) newRun(tenantID string) *model.PlanningRun {
	return &model.PlanningRun{
		TenantID:  tenantID,
		ProjectID: s.projectID,
		TaskID:    s.taskID,
		Status:    model.PlanningStatusQueued,
	}
}

func (s *PlanningRunStorageSuite) TestCreate_SavesAndRetrieves() {
	ctx := tenant.Set(context.Background(), "tenant-create")
	run := s.newRun("tenant-create")

	err := s.store.Create(ctx, run)
	s.Require().NoError(err)
	s.False(run.ID.IsZero(), "should assign ID")
	s.False(run.CreatedAt.IsZero(), "should set createdAt")
	s.False(run.UpdatedAt.IsZero(), "should set updatedAt")

	found, err := s.store.FindByID(ctx, run.ID)
	s.Require().NoError(err)
	s.Equal(model.PlanningStatusQueued, found.Status)
	s.Equal(s.taskID, found.TaskID)
	s.Equal(s.projectID, found.ProjectID)
}

func (s *PlanningRunStorageSuite) TestFindActiveByTaskID_ReturnsActive() {
	ctx := tenant.Set(context.Background(), "tenant-active")
	run := s.newRun("tenant-active")
	run.Status = model.PlanningStatusAnalyzing

	err := s.store.Create(ctx, run)
	s.Require().NoError(err)

	found, err := s.store.FindActiveByTaskID(ctx, s.taskID)
	s.Require().NoError(err)
	s.Equal(run.ID, found.ID)
	s.Equal(model.PlanningStatusAnalyzing, found.Status)
}

func (s *PlanningRunStorageSuite) TestFindActiveByTaskID_IgnoresTerminal() {
	ctx := tenant.Set(context.Background(), "tenant-terminal")

	// Create runs in terminal statuses — should be ignored.
	for _, status := range []model.PlanningStatus{
		model.PlanningStatusApproved,
		model.PlanningStatusRejected,
		model.PlanningStatusFailed,
	} {
		run := s.newRun("tenant-terminal")
		run.Status = status
		err := s.store.Create(ctx, run)
		s.Require().NoError(err)
	}

	_, err := s.store.FindActiveByTaskID(ctx, s.taskID)
	s.ErrorIs(err, agent.ErrPlanningRunNotFound, "terminal runs should not be returned")
}

func (s *PlanningRunStorageSuite) TestFindActiveByTaskID_TenantIsolation() {
	ctxA := tenant.Set(context.Background(), "tenant-iso-a")
	ctxB := tenant.Set(context.Background(), "tenant-iso-b")

	run := s.newRun("tenant-iso-a")
	err := s.store.Create(ctxA, run)
	s.Require().NoError(err)

	// Tenant B should not see tenant A's active run.
	_, err = s.store.FindActiveByTaskID(ctxB, s.taskID)
	s.ErrorIs(err, agent.ErrPlanningRunNotFound, "tenant isolation violated")
}

func (s *PlanningRunStorageSuite) TestUpdateStatus_ChangesStatus() {
	ctx := tenant.Set(context.Background(), "tenant-update")
	run := s.newRun("tenant-update")

	err := s.store.Create(ctx, run)
	s.Require().NoError(err)

	err = s.store.UpdateStatus(ctx, run.ID, model.PlanningStatusAnalyzing)
	s.Require().NoError(err)

	found, err := s.store.FindByID(ctx, run.ID)
	s.Require().NoError(err)
	s.Equal(model.PlanningStatusAnalyzing, found.Status)
	s.True(found.UpdatedAt.After(found.CreatedAt) || found.UpdatedAt.Equal(found.CreatedAt))
}

func (s *PlanningRunStorageSuite) TestSetCompleted_SetsFieldsAndTimestamp() {
	ctx := tenant.Set(context.Background(), "tenant-complete")
	run := s.newRun("tenant-complete")

	err := s.store.Create(ctx, run)
	s.Require().NoError(err)

	err = s.store.SetCompleted(ctx, run.ID, model.PlanningStatusApproved, 5)
	s.Require().NoError(err)

	found, err := s.store.FindByID(ctx, run.ID)
	s.Require().NoError(err)
	s.Equal(model.PlanningStatusApproved, found.Status)
	s.Equal(5, found.SubtaskCount)
	s.NotNil(found.CompletedAt, "completedAt should be set")
}

func (s *PlanningRunStorageSuite) TestEnsureIndexes_CreatesExpected() {
	// EnsureIndexes was called in SetupSuite — verify it's idempotent.
	err := s.store.EnsureIndexes(context.Background())
	s.Require().NoError(err)

	cursor, err := s.ses.Collection("planning_runs").Indexes().List(context.Background())
	s.Require().NoError(err)

	var indexes []bson.M
	s.Require().NoError(cursor.All(context.Background(), &indexes))
	// _id index + 2 compound indexes.
	s.GreaterOrEqual(len(indexes), 3)

	// Verify not found error for non-existent run.
	ctx := tenant.Set(context.Background(), "tenant-notfound")
	_, err = s.store.FindByID(ctx, bson.NewObjectID())
	s.ErrorIs(err, agent.ErrPlanningRunNotFound)
}
