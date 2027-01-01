// Package storage — plan_storage.go implements PlanStorage using MongoDB.
// Stores LLM-generated plans in the planning_plans collection for review.
// Uses mg.WithTenant for tenant isolation (called from Temporal activities).
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ agent.PlanStorage = (*PlanMongoStorage)(nil)

const planCollectionName = "planning_plans"

// PlanMongoStorage implements agent.PlanStorage using MongoDB.
type PlanMongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewPlanMongoStorage creates a new PlanMongoStorage.
func NewPlanMongoStorage(session *mg.Session, log *zap.Logger) *PlanMongoStorage {
	return &PlanMongoStorage{
		coll:   session.Collection(planCollectionName),
		log:    log.Named("plan-storage"),
		timeFn: utc.DefaultTimeFn(),
	}
}

// SetTimeFn allows injecting a custom time function for testing.
func (s *PlanMongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// SavePlan inserts a new StoredPlan into MongoDB.
func (s *PlanMongoStorage) SavePlan(ctx context.Context, plan *model.StoredPlan) error {
	now := s.timeFn()
	plan.CreatedAt = now
	plan.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, plan)
	if err != nil {
		return fmt.Errorf("insert plan: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		plan.ID = oid
	}

	logctx.L(ctx, s.log).Debug("saved plan",
		zap.String("id", plan.ID.Hex()),
		zap.String("planningRunID", plan.PlanningRunID.Hex()),
		zap.Int("subtaskCount", plan.Plan.SubtaskCount),
	)
	return nil
}

// FindByPlanningRunID returns the plan associated with a planning run.
func (s *PlanMongoStorage) FindByPlanningRunID(ctx context.Context, runID bson.ObjectID) (*model.StoredPlan, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "planningRunID", Value: runID},
	})

	var plan model.StoredPlan
	err := s.coll.FindOne(ctx, filter).Decode(&plan)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("plan not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find plan by run ID: %w", err)
	}
	return &plan, nil
}

// UpdatePlan replaces the plan content (for edits during review).
func (s *PlanMongoStorage) UpdatePlan(ctx context.Context, id bson.ObjectID, plan *model.GeneratedPlan) error {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "plan", Value: plan},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update plan: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("plan not found")
	}
	return nil
}

// DeleteByPlanningRunID removes the plan for a rejected run.
func (s *PlanMongoStorage) DeleteByPlanningRunID(ctx context.Context, runID bson.ObjectID) error {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "planningRunID", Value: runID},
	})

	result, err := s.coll.DeleteMany(ctx, filter)
	if err != nil {
		return fmt.Errorf("delete plan: %w", err)
	}

	if result.DeletedCount > 0 {
		logctx.L(ctx, s.log).Debug("deleted plan", zap.String("planningRunID", runID.Hex()))
	}
	return nil
}

// EnsureIndexes creates required indexes on the planning_plans collection.
func (s *PlanMongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "planningRunID", Value: 1},
			},
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure plan indexes: %w", err)
	}
	return nil
}
