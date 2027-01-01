// Package storage provides MongoDB-backed thought persistence.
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

	"iamhero.dev/internal/thought"
	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ thought.Storage = (*MongoStorage)(nil)

const collectionName = "thoughts"

// MongoStorage implements thought.Storage using MongoDB.
type MongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewMongoStorage creates a new MongoStorage for thoughts.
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

// Create inserts a new thought document.
func (s *MongoStorage) Create(ctx context.Context, t *model.Thought) error {
	now := s.timeFn()
	t.CreatedAt = now
	t.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, t)
	if mongo.IsDuplicateKeyError(err) {
		return thought.ErrThoughtExists
	}
	if err != nil {
		return fmt.Errorf("create thought: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		t.ID = oid
	}
	return nil
}

// FindByID finds a thought by its ObjectID with tenant isolation.
func (s *MongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.Thought, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, err
	}
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})

	var t model.Thought
	err := s.coll.FindOne(ctx, filter).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, thought.ErrThoughtNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find thought by id: %w", err)
	}
	return &t, nil
}

// FindByProjectID returns all active (non-deleted) thoughts for a project,
// ordered by creation time descending (newest first).
func (s *MongoStorage) FindByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Thought, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, err
	}
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})

	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}})
	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find thoughts by project: %w", err)
	}
	defer cursor.Close(ctx)

	thoughts := make([]*model.Thought, 0)
	if err := cursor.All(ctx, &thoughts); err != nil {
		return nil, fmt.Errorf("decode thoughts: %w", err)
	}
	return thoughts, nil
}

// Update replaces all mutable fields of an existing thought.
// The caller MUST load the thought from storage first; passing a partial
// Thought will overwrite fields (content, source, tags) with zero values.
func (s *MongoStorage) Update(ctx context.Context, t *model.Thought) error {
	if err := denyScoped(ctx); err != nil {
		return err
	}
	t.UpdatedAt = s.timeFn()

	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: t.ID},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "content", Value: t.Content},
			{Key: "status", Value: t.Status},
			{Key: "source", Value: t.Source},
			{Key: "crystallizedTaskID", Value: t.CrystallizedTaskID},
			{Key: "tags", Value: t.Tags},
			// The loaded triage goes back as it was; UpdateContent clears it
			// so the edited text gets a new suggestion (HERO-315).
			{Key: "triage", Value: t.Triage},
			{Key: "updatedAt", Value: t.UpdatedAt},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update thought: %w", err)
	}
	if result.MatchedCount == 0 {
		return thought.ErrThoughtNotFound
	}
	return nil
}

// SoftDelete sets the deletedAt field on a thought.
func (s *MongoStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	if err := denyScoped(ctx); err != nil {
		return err
	}
	filter := mg.WithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})
	now := s.timeFn()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "deletedAt", Value: now},
			{Key: "updatedAt", Value: now},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("soft delete thought: %w", err)
	}
	if result.MatchedCount == 0 {
		return thought.ErrThoughtNotFound
	}
	return nil
}
