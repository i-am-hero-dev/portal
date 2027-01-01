// Package storage provides MongoDB-backed task persistence.
// This file implements comment storage using a separate "task_comments" collection.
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

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var (
	_ task.CommentStorage = (*CommentMongoStorage)(nil)
	_ task.DeletedWork    = (*CommentMongoStorage)(nil)
)

// fieldCreatedAt is the comment's creation time, spelled once.
const fieldCreatedAt = "createdAt"

// CommentMongoStorage implements task.CommentStorage using MongoDB.
type CommentMongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewCommentMongoStorage creates a new CommentMongoStorage.
func NewCommentMongoStorage(session *mg.Session, log *zap.Logger) *CommentMongoStorage {
	return &CommentMongoStorage{
		coll:   session.Collection("task_comments"),
		log:    log,
		timeFn: utc.DefaultTimeFn(),
	}
}

// SetTimeFn allows injecting a custom time function for testing.
func (s *CommentMongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// Create inserts a new comment document.
func (s *CommentMongoStorage) Create(ctx context.Context, c *model.Comment) error {
	now := s.timeFn()
	c.CreatedAt = now
	c.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, c)
	if mongo.IsDuplicateKeyError(err) {
		return task.ErrCommentExists
	}
	if err != nil {
		return fmt.Errorf("create comment: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		c.ID = oid
	}
	return nil
}

// FindByTaskID returns all non-deleted comments for a task, sorted chronologically (oldest first).
func (s *CommentMongoStorage) FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: taskID},
		{Key: "deletedAt", Value: nil},
	})

	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}})
	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find comments by task: %w", err)
	}

	var comments []*model.Comment
	if err := cursor.All(ctx, &comments); err != nil {
		return nil, fmt.Errorf("decode comments: %w", err)
	}
	model.ByDecision(comments)
	model.SortComments(comments) // MongoDB may give two of the same millisecond in any order
	return comments, nil
}

// CountNotByUserSince counts the live comments of a task written after since
// by an agent or the system. A comment with no author type is an old user
// comment and never counts. The (tenantID, taskID, createdAt) index bounds
// the range; no comment is decoded.
func (s *CommentMongoStorage) CountNotByUserSince(ctx context.Context, taskID bson.ObjectID, since time.Time) (int, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: fieldCreatedAt, Value: bson.D{{Key: "$gt", Value: since}}},
		{Key: "authorType", Value: bson.D{{Key: opExists, Value: true}, {Key: "$nin", Value: bson.A{"", "user"}}}},
	})
	n, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count new comments: %w", err)
	}
	return int(n), nil
}

// FindByID finds a comment by its ObjectID with tenant isolation.
func (s *CommentMongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.Comment, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "deletedAt", Value: nil},
	})

	var c model.Comment
	err := s.coll.FindOne(ctx, filter).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, task.ErrCommentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find comment by id: %w", err)
	}
	return &c, nil
}

// SoftDelete sets the deletedAt field on a comment.
func (s *CommentMongoStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "deletedAt", Value: nil},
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
		return fmt.Errorf("soft delete comment: %w", err)
	}
	if result.MatchedCount == 0 {
		return task.ErrCommentNotFound
	}
	return nil
}
