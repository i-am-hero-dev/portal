// Package storage provides MongoDB-backed agent action persistence.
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
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ agent.Storage = (*MongoStorage)(nil)

const collectionName = "agent_actions"

// MongoStorage implements agent.Storage using MongoDB.
type MongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewMongoStorage creates a new MongoStorage for agent actions.
func NewMongoStorage(session *mg.Session, log *zap.Logger) *MongoStorage {
	return &MongoStorage{
		coll:   session.Collection(collectionName),
		log:    log,
		timeFn: utc.DefaultTimeFn(),
	}
}

// SetTimeFn allows injecting a custom time function for testing.
func (s *MongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// Create inserts a new agent action document.
func (s *MongoStorage) Create(ctx context.Context, action *model.AgentAction) error {
	now := s.timeFn()
	action.CreatedAt = now
	action.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, action)
	if err != nil {
		return fmt.Errorf("create agent action: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		action.ID = oid
	}
	return nil
}

// FindByID finds an agent action by its ObjectID with tenant isolation.
func (s *MongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.AgentAction, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
	})

	var action model.AgentAction
	err := s.coll.FindOne(ctx, filter).Decode(&action)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agent.ErrActionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find agent action by id: %w", err)
	}
	return &action, nil
}

// FindByProject returns all agent actions for a project,
// ordered by startedAt descending (newest first).
func (s *MongoStorage) FindByProject(ctx context.Context, projectID bson.ObjectID) ([]*model.AgentAction, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
	})

	opts := options.Find().SetSort(bson.D{{Key: "startedAt", Value: -1}})
	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find agent actions by project: %w", err)
	}
	defer cursor.Close(ctx)

	actions := make([]*model.AgentAction, 0)
	if err := cursor.All(ctx, &actions); err != nil {
		return nil, fmt.Errorf("decode agent actions: %w", err)
	}
	return actions, nil
}

// GetMetrics aggregates action metrics for a project using a MongoDB aggregation
// pipeline. Calculates totals, status counts, acceptance rate, and per-type counts
// server-side without loading all documents into memory.
func (s *MongoStorage) GetMetrics(ctx context.Context, projectID bson.ObjectID) (*model.ActionMetrics, error) {
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
	})

	pipeline := bson.A{
		bson.D{{Key: "$match", Value: filter}},
		bson.D{{Key: "$facet", Value: bson.D{
			{Key: "byStatus", Value: bson.A{
				bson.D{{Key: "$group", Value: bson.D{
					{Key: "_id", Value: "$status"},
					{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
				}}},
			}},
			{Key: "byType", Value: bson.A{
				bson.D{{Key: "$group", Value: bson.D{
					{Key: "_id", Value: "$actionType"},
					{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
				}}},
			}},
			{Key: "byDecision", Value: bson.A{
				bson.D{{Key: "$match", Value: bson.D{
					{Key: "userDecision", Value: bson.D{{Key: "$ne", Value: ""}}},
				}}},
				bson.D{{Key: "$group", Value: bson.D{
					{Key: "_id", Value: "$userDecision"},
					{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
				}}},
			}},
		}}},
	}

	cursor, err := s.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("aggregate agent metrics: %w", err)
	}
	defer cursor.Close(ctx)

	// The facet stage always produces exactly one result document.
	type groupResult struct {
		ID    string `bson:"_id"`
		Count int    `bson:"count"`
	}
	type facetResult struct {
		ByStatus   []groupResult `bson:"byStatus"`
		ByType     []groupResult `bson:"byType"`
		ByDecision []groupResult `bson:"byDecision"`
	}

	var results []facetResult
	if err := cursor.All(ctx, &results); err != nil {
		return nil, fmt.Errorf("decode agent metrics: %w", err)
	}

	metrics := &model.ActionMetrics{
		CountByType: make(map[model.ActionType]int),
	}
	if len(results) == 0 {
		return metrics, nil
	}

	facet := results[0]
	for _, s := range facet.ByStatus {
		metrics.TotalActions += s.Count
		switch model.ActionStatus(s.ID) {
		case model.StatusSuccess:
			metrics.SuccessCount = s.Count
		case model.StatusFailure:
			metrics.FailureCount = s.Count
		}
	}

	for _, t := range facet.ByType {
		metrics.CountByType[model.ActionType(t.ID)] = t.Count
	}

	var totalDecisions, approved int
	for _, d := range facet.ByDecision {
		totalDecisions += d.Count
		if model.UserDecision(d.ID) == model.DecisionApproved {
			approved = d.Count
		}
	}
	if totalDecisions > 0 {
		metrics.AcceptanceRate = float64(approved) / float64(totalDecisions)
	}

	return metrics, nil
}

// UpdateStatus updates the status, completedAt, and summary of an agent action.
func (s *MongoStorage) UpdateStatus(ctx context.Context, action *model.AgentAction) error {
	action.UpdatedAt = s.timeFn()

	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: action.ID},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: action.Status},
			{Key: "completedAt", Value: action.CompletedAt},
			{Key: "summary", Value: action.Summary},
			{Key: "updatedAt", Value: action.UpdatedAt},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update agent action status: %w", err)
	}
	if result.MatchedCount == 0 {
		return agent.ErrActionNotFound
	}
	return nil
}

// UpdateDecision records a user decision on an agent action.
func (s *MongoStorage) UpdateDecision(ctx context.Context, action *model.AgentAction) error {
	action.UpdatedAt = s.timeFn()

	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: action.ID},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "userDecision", Value: action.UserDecision},
			{Key: "decisionAt", Value: action.DecisionAt},
			{Key: "updatedAt", Value: action.UpdatedAt},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update agent action decision: %w", err)
	}
	if result.MatchedCount == 0 {
		return agent.ErrActionNotFound
	}
	return nil
}
