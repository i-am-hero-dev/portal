// Package storage — planning_run_storage.go implements PlanningRunStorage
// using MongoDB. All methods use mg.WithTenant (not MustWithTenant) because
// this storage is called from both HTTP handlers and Temporal activities.
// Activities have no HTTP session, so MustWithTenant would panic.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ agent.PlanningRunStorage = (*PlanningRunMongoStorage)(nil)

const planningRunCollectionName = "planning_runs"

// PlanningRunMongoStorage implements agent.PlanningRunStorage using MongoDB.
type PlanningRunMongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewPlanningRunMongoStorage creates a new PlanningRunMongoStorage.
func NewPlanningRunMongoStorage(session *mg.Session, log *zap.Logger) *PlanningRunMongoStorage {
	return &PlanningRunMongoStorage{
		coll:   session.Collection(planningRunCollectionName),
		log:    log.Named("planning-run-storage"),
		timeFn: utc.DefaultTimeFn(),
	}
}

// SetTimeFn allows injecting a custom time function for testing.
func (s *PlanningRunMongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// Create inserts a new PlanningRun into MongoDB. Sets CreatedAt/UpdatedAt
// and assigns the generated ID back to the struct.
func (s *PlanningRunMongoStorage) Create(ctx context.Context, run *model.PlanningRun) error {
	now := s.timeFn()
	run.CreatedAt = now
	run.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, run)
	if err != nil {
		return fmt.Errorf("insert planning run: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		run.ID = oid
	}

	logctx.L(ctx, s.log).Debug("created planning run",
		zap.String("id", run.ID.Hex()),
		zap.String("taskID", run.TaskID.Hex()),
		zap.String("status", string(run.Status)),
	)
	return nil
}

// FindByID finds a planning run by ID with tenant isolation.
func (s *PlanningRunMongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.PlanningRun, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})

	var run model.PlanningRun
	err := s.coll.FindOne(ctx, filter).Decode(&run)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agent.ErrPlanningRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find planning run by id: %w", err)
	}
	return &run, nil
}

// FindActiveByTaskID finds a non-terminal PlanningRun for a task. A run is
// "active" if its status is not approved, rejected, or failed. Only one
// active run should exist per task at a time (enforced by the service layer).
func (s *PlanningRunMongoStorage) FindActiveByTaskID(ctx context.Context, taskID bson.ObjectID) (*model.PlanningRun, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "taskID", Value: taskID},
		{Key: "status", Value: bson.D{
			{Key: "$nin", Value: bson.A{
				model.PlanningStatusApproved,
				model.PlanningStatusRejected,
				model.PlanningStatusFailed,
			}},
		}},
	})

	var run model.PlanningRun
	err := s.coll.FindOne(ctx, filter).Decode(&run)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agent.ErrPlanningRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find active planning run: %w", err)
	}
	return &run, nil
}

// UpdateStatus changes the status of a planning run and bumps updatedAt.
func (s *PlanningRunMongoStorage) UpdateStatus(ctx context.Context, id bson.ObjectID, status model.PlanningStatus) error {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update planning run status: %w", err)
	}
	if result.MatchedCount == 0 {
		return agent.ErrPlanningRunNotFound
	}
	return nil
}

// UpdateWorkflowID sets the Temporal workflow run ID on a planning run.
// Called after a successful workflow start to link the run to its execution.
func (s *PlanningRunMongoStorage) UpdateWorkflowID(ctx context.Context, id bson.ObjectID, workflowID string) error {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "workflowID", Value: workflowID},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update planning run workflow ID: %w", err)
	}
	if result.MatchedCount == 0 {
		return agent.ErrPlanningRunNotFound
	}
	return nil
}

// UpdateStatusWithError sets both status and error message, used when a
// planning workflow fails and needs to record the failure reason.
func (s *PlanningRunMongoStorage) UpdateStatusWithError(
	ctx context.Context, id bson.ObjectID, status model.PlanningStatus, errMsg string,
) error {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "errorMessage", Value: errMsg},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update planning run status with error: %w", err)
	}
	if result.MatchedCount == 0 {
		return agent.ErrPlanningRunNotFound
	}
	return nil
}

// SetCompleted marks a planning run as completed: sets terminal status,
// subtask count, and completedAt timestamp in a single atomic update.
func (s *PlanningRunMongoStorage) SetCompleted(
	ctx context.Context, id bson.ObjectID, status model.PlanningStatus, subtaskCount int,
) error {
	now := s.timeFn()
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "subtaskCount", Value: subtaskCount},
			{Key: "completedAt", Value: now},
			{Key: "updatedAt", Value: now},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("set planning run completed: %w", err)
	}
	if result.MatchedCount == 0 {
		return agent.ErrPlanningRunNotFound
	}
	return nil
}

// FindLatestByTaskID returns the most recent PlanningRun for a task,
// regardless of status. Used by GetPlanningStatus to show the last known
// state when no active run exists.
func (s *PlanningRunMongoStorage) FindLatestByTaskID(ctx context.Context, taskID bson.ObjectID) (*model.PlanningRun, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "taskID", Value: taskID},
	})
	opts := options.FindOne().SetSort(bson.D{
		{Key: "createdAt", Value: -1},
	})

	var run model.PlanningRun
	err := s.coll.FindOne(ctx, filter, opts).Decode(&run)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agent.ErrPlanningRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find latest planning run: %w", err)
	}
	return &run, nil
}
