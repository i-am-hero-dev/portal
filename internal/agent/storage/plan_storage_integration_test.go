//go:build integration

// Package storage_test — plan_storage_integration_test.go runs integration tests
// for PlanMongoStorage against a real MongoDB instance via dockertest.
package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// PlanStorageIntegrationSuite runs integration tests for PlanMongoStorage.
type PlanStorageIntegrationSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	storage        *storage.PlanMongoStorage
}

func (s *PlanStorageIntegrationSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_planning_plans")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.storage = storage.NewPlanMongoStorage(ses, zap.NewNop())
	err = s.storage.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}

func (s *PlanStorageIntegrationSuite) TearDownSuite() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if s.ses != nil {
		_ = s.ses.Client().Disconnect(ctx)
	}
	if s.mongoContainer != nil {
		_ = s.mongoContainer.Stop()
	}
}

func (s *PlanStorageIntegrationSuite) TearDownTest() {
	_, err := s.ses.Collection("planning_plans").DeleteMany(context.Background(), bson.D{})
	s.NoError(err)
}

func TestPlanStorageIntegrationSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(PlanStorageIntegrationSuite))
}

// newStoredPlan creates a StoredPlan with realistic data for testing.
func (s *PlanStorageIntegrationSuite) newStoredPlan(tenantID string) *model.StoredPlan {
	return &model.StoredPlan{
		TenantID:      tenantID,
		ProjectID:     bson.NewObjectID(),
		TaskID:        bson.NewObjectID(),
		PlanningRunID: bson.NewObjectID(),
		Plan:          s.samplePlan(),
	}
}

// samplePlan builds a GeneratedPlan with two subtasks for test assertions.
func (s *PlanStorageIntegrationSuite) samplePlan() model.GeneratedPlan {
	return model.GeneratedPlan{
		TaskID:       "TASK-1",
		SubtaskCount: 2,
		Subtasks: []model.PlanSubtask{
			{
				Order:       1,
				Title:       "Set up database schema",
				Description: "Create tables for user data",
				Complexity:  model.ComplexityLow,
				Rationale:   "Foundation for other subtasks",
			},
			{
				Order:       2,
				Title:       "Implement API endpoints",
				Description: "REST handlers for CRUD",
				Complexity:  model.ComplexityMedium,
				DependsOn:   []int{1},
				Rationale:   "Depends on schema being ready",
			},
		},
		TotalComplexity: "medium",
		EstimatedEffort: "3 hours",
		GeneratedAt:     utc.Now(),
	}
}

// requireNotFoundErr asserts that err is an errx.Error with KindNotFound.
func (s *PlanStorageIntegrationSuite) requireNotFoundErr(err error) {
	s.Require().Error(err)
	var domainErr *errx.Error
	s.Require().True(errors.As(err, &domainErr), "expected errx.Error, got %T", err)
	s.Equal(errx.KindNotFound, domainErr.Kind(), "expected KindNotFound")
}

func (s *PlanStorageIntegrationSuite) TestSavePlan_SavesAndRetrieves() {
	ctx := tenant.Set(context.Background(), "tenant-save")
	plan := s.newStoredPlan("tenant-save")

	err := s.storage.SavePlan(ctx, plan)
	s.Require().NoError(err)
	s.False(plan.ID.IsZero(), "should assign ID after insert")
	s.False(plan.CreatedAt.IsZero(), "should set createdAt")
	s.False(plan.UpdatedAt.IsZero(), "should set updatedAt")

	found, err := s.storage.FindByPlanningRunID(ctx, plan.PlanningRunID)
	s.Require().NoError(err)
	s.Equal(plan.ID, found.ID)
	s.Equal(plan.PlanningRunID, found.PlanningRunID)
	s.Equal(plan.TaskID, found.TaskID)
	s.Equal(2, found.Plan.SubtaskCount)
	s.Equal("Set up database schema", found.Plan.Subtasks[0].Title)
	s.Equal("Implement API endpoints", found.Plan.Subtasks[1].Title)
}

func (s *PlanStorageIntegrationSuite) TestFindByPlanningRunID_ReturnsCorrectPlan() {
	ctx := tenant.Set(context.Background(), "tenant-find")
	plan1 := s.newStoredPlan("tenant-find")
	plan2 := s.newStoredPlan("tenant-find")

	s.Require().NoError(s.storage.SavePlan(ctx, plan1))
	s.Require().NoError(s.storage.SavePlan(ctx, plan2))

	// Each plan is found by its own PlanningRunID.
	found1, err := s.storage.FindByPlanningRunID(ctx, plan1.PlanningRunID)
	s.Require().NoError(err)
	s.Equal(plan1.ID, found1.ID)

	found2, err := s.storage.FindByPlanningRunID(ctx, plan2.PlanningRunID)
	s.Require().NoError(err)
	s.Equal(plan2.ID, found2.ID)
}

func (s *PlanStorageIntegrationSuite) TestFindByPlanningRunID_NotFound_ReturnsError() {
	ctx := tenant.Set(context.Background(), "tenant-nf")
	_, err := s.storage.FindByPlanningRunID(ctx, bson.NewObjectID())
	s.requireNotFoundErr(err)
}

func (s *PlanStorageIntegrationSuite) TestFindByPlanningRunID_TenantIsolation() {
	ctxA := tenant.Set(context.Background(), "tenant-iso-a")
	ctxB := tenant.Set(context.Background(), "tenant-iso-b")

	plan := s.newStoredPlan("tenant-iso-a")
	s.Require().NoError(s.storage.SavePlan(ctxA, plan))

	// Tenant B must not see tenant A's plan.
	_, err := s.storage.FindByPlanningRunID(ctxB, plan.PlanningRunID)
	s.requireNotFoundErr(err)

	// Tenant A can still see its own plan.
	found, err := s.storage.FindByPlanningRunID(ctxA, plan.PlanningRunID)
	s.Require().NoError(err)
	s.Equal(plan.ID, found.ID)
}

func (s *PlanStorageIntegrationSuite) TestUpdatePlan_ModifiesSubtasks() {
	ctx := tenant.Set(context.Background(), "tenant-update")
	plan := s.newStoredPlan("tenant-update")
	s.Require().NoError(s.storage.SavePlan(ctx, plan))

	// Modify the plan: add a third subtask and change the first title.
	updated := s.samplePlan()
	updated.Subtasks[0].Title = "Updated schema setup"
	updated.Subtasks = append(updated.Subtasks, model.PlanSubtask{
		Order:       3,
		Title:       "Write integration tests",
		Description: "Full-stack test coverage",
		Complexity:  model.ComplexityHigh,
		DependsOn:   []int{1, 2},
		Rationale:   "Verify end-to-end flow",
	})
	updated.SubtaskCount = 3

	err := s.storage.UpdatePlan(ctx, plan.ID, &updated)
	s.Require().NoError(err)

	found, err := s.storage.FindByPlanningRunID(ctx, plan.PlanningRunID)
	s.Require().NoError(err)
	s.Len(found.Plan.Subtasks, 3)
	s.Equal("Updated schema setup", found.Plan.Subtasks[0].Title)
	s.Equal("Write integration tests", found.Plan.Subtasks[2].Title)
	s.Equal(3, found.Plan.SubtaskCount)
	s.True(found.UpdatedAt.After(found.CreatedAt) || found.UpdatedAt.Equal(found.CreatedAt))
}

func (s *PlanStorageIntegrationSuite) TestUpdatePlan_NotFound_ReturnsError() {
	ctx := tenant.Set(context.Background(), "tenant-upd-nf")
	plan := s.samplePlan()
	err := s.storage.UpdatePlan(ctx, bson.NewObjectID(), &plan)
	s.requireNotFoundErr(err)
}

func (s *PlanStorageIntegrationSuite) TestDeleteByPlanningRunID_RemovesPlan() {
	ctx := tenant.Set(context.Background(), "tenant-del")
	plan := s.newStoredPlan("tenant-del")
	s.Require().NoError(s.storage.SavePlan(ctx, plan))

	// Verify it exists first.
	_, err := s.storage.FindByPlanningRunID(ctx, plan.PlanningRunID)
	s.Require().NoError(err)

	err = s.storage.DeleteByPlanningRunID(ctx, plan.PlanningRunID)
	s.Require().NoError(err)

	// Should be gone now.
	_, err = s.storage.FindByPlanningRunID(ctx, plan.PlanningRunID)
	s.requireNotFoundErr(err)
}

func (s *PlanStorageIntegrationSuite) TestDeleteByPlanningRunID_NotFound_NoError() {
	ctx := tenant.Set(context.Background(), "tenant-del-nf")

	// Deleting a non-existent plan should not error (DeleteMany returns DeletedCount=0).
	err := s.storage.DeleteByPlanningRunID(ctx, bson.NewObjectID())
	s.Require().NoError(err)
}

func (s *PlanStorageIntegrationSuite) TestEnsureIndexes_CreatesExpected() {
	// EnsureIndexes was called in SetupSuite — verify idempotency.
	err := s.storage.EnsureIndexes(context.Background())
	s.Require().NoError(err)

	cursor, err := s.ses.Collection("planning_plans").Indexes().List(context.Background())
	s.Require().NoError(err)

	var indexes []bson.M
	s.Require().NoError(cursor.All(context.Background(), &indexes))
	// _id index + 1 compound index (tenantID + planningRunID).
	s.GreaterOrEqual(len(indexes), 2)
}
