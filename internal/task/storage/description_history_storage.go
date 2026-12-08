// Package storage — description_history_storage.go persists description edits
// in the "task_description_history" collection (append-only).
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ task.DescriptionHistoryStorage = (*DescriptionHistoryMongoStorage)(nil)

// maxHistoryEntries bounds one listing; older edits stay in the collection.
const maxHistoryEntries = 100

// DescriptionHistoryMongoStorage implements task.DescriptionHistoryStorage.
type DescriptionHistoryMongoStorage struct {
	coll   *mongo.Collection
	timeFn func() time.Time
}

// NewDescriptionHistoryMongoStorage creates the storage.
func NewDescriptionHistoryMongoStorage(session *mg.Session) *DescriptionHistoryMongoStorage {
	return &DescriptionHistoryMongoStorage{
		coll:   session.Collection("task_description_history"),
		timeFn: utc.DefaultTimeFn(),
	}
}

// Create appends one change; ChangedAt is set here.
func (s *DescriptionHistoryMongoStorage) Create(ctx context.Context, c *model.DescriptionChange) error {
	c.ChangedAt = s.timeFn()
	res, err := s.coll.InsertOne(ctx, c)
	if err != nil {
		return fmt.Errorf("insert description change: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		c.ID = oid
	}
	return nil
}

// FindByTaskID returns the newest changes first.
func (s *DescriptionHistoryMongoStorage) FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.DescriptionChange, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}})
	opts := options.Find().SetSort(bson.D{{Key: "changedAt", Value: -1}}).SetLimit(maxHistoryEntries)
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find description history: %w", err)
	}
	out := []*model.DescriptionChange{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode description history: %w", err)
	}
	return out, nil
}

// EnsureIndexes creates the listing index.
func (s *DescriptionHistoryMongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "changedAt", Value: -1}},
	}})
	if err != nil {
		return fmt.Errorf("ensure description history indexes: %w", err)
	}
	return nil
}
