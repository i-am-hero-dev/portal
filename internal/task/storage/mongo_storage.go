// Package storage provides MongoDB-backed task persistence.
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

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ task.Storage = (*MongoStorage)(nil)

// MongoStorage implements task.Storage using MongoDB.
type MongoStorage struct {
	coll        *mongo.Collection
	counterColl *mongo.Collection
	log         *zap.Logger
	timeFn      func() time.Time
}

// NewMongoStorage creates a new MongoStorage for tasks.
// Uses two collections: "tasks" for task documents and "task_counters"
// for atomic per-project sequential numbering.
func NewMongoStorage(session *mg.Session, log *zap.Logger) *MongoStorage {
	return &MongoStorage{
		coll:        session.Collection("tasks"),
		counterColl: session.Collection("task_counters"),
		log:         log,
		timeFn:      utc.DefaultTimeFn(),
	}
}

// SetTimeFn allows injecting a custom time function for testing.
func (s *MongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// Create inserts a new task document.
func (s *MongoStorage) Create(ctx context.Context, t *model.Task) error {
	now := s.timeFn()
	t.CreatedAt = now
	t.UpdatedAt = now
	t.SearchTokens = search.IndexTokens(t)

	result, err := s.coll.InsertOne(ctx, t)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) && !filedTwice(err) && !findingTwice(err) {
			// The driver's text names the collection, the index and the
			// tenant, and a person reads this message.
			logctx.L(ctx, s.log).Warn("task key is taken", zap.String("key", t.Key), zap.String("projectID", t.ProjectID.Hex()))
			return errx.Conflict("the task key " + t.Key + " is already taken, try again for the next number")
		}
		return fmt.Errorf("create task: %w", orFiledTwice(orFindingTwice(err)))
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		t.ID = oid
	}
	return nil
}

// FindByID finds a task by its ObjectID with tenant isolation.
func (s *MongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "deletedAt", Value: nil},
	})
	if err != nil {
		return nil, err
	}

	var t model.Task
	err = s.coll.FindOne(ctx, filter).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, task.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find task by id: %w", err)
	}
	return &t, nil
}

// FindByKey finds a task by its JIRA-like key (e.g., "HERO-1").
func (s *MongoStorage) FindByKey(ctx context.Context, key string) (*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "key", Value: key},
		{Key: "deletedAt", Value: nil},
	})

	var t model.Task
	err := s.coll.FindOne(ctx, filter).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, task.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find task by key: %w", err)
	}
	return &t, nil
}

// FindByProjectID returns all active (non-deleted) root-level tasks for a project,
// ordered by task number descending (newest first). Subtasks are excluded;
// use FindByParentID to fetch a task's children.
func (s *MongoStorage) FindByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "parentTaskID", Value: nil},
		{Key: "deletedAt", Value: nil},
	})

	opts := options.Find().SetSort(bson.D{{Key: "number", Value: -1}})
	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find tasks by project: %w", err)
	}

	var tasks []*model.Task
	if err := cursor.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode tasks: %w", err)
	}
	return tasks, nil
}

// FindByParentID returns subtasks of a parent task, sorted by dependencyOrder ascending.
// Excludes soft-deleted tasks and applies tenant isolation.
func (s *MongoStorage) FindByParentID(ctx context.Context, parentID bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "parentTaskID", Value: parentID},
		{Key: "deletedAt", Value: nil},
	})

	opts := options.Find().SetSort(bson.D{
		{Key: "dependencyOrder", Value: 1},
		{Key: "number", Value: 1},
	})
	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find subtasks by parent: %w", err)
	}

	var tasks []*model.Task
	if err := cursor.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode subtasks: %w", err)
	}
	return tasks, nil
}

// CountByParentAndStatus counts subtasks of a parent that are NOT in the given status.
// Used to check if all subtasks are "done" for auto-completion.
func (s *MongoStorage) CountByParentAndStatus(ctx context.Context, parentID bson.ObjectID, status string) (int64, error) {
	filter := scoped(ctx, bson.D{
		{Key: "parentTaskID", Value: parentID},
		// cancelled subtasks are dropped work and someday ones parked ideas
		// (HERO-147): neither holds the parent open
		{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{status, model.StatusCancelled, model.StatusSomeday}}}},
		{Key: "deletedAt", Value: nil},
	})
	count, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count subtasks: %w", err)
	}
	return count, nil
}

// Update updates an existing task's mutable fields.
// NOTE: staleAt and daysSinceLastChange are intentionally EXCLUDED from this
// $set document. They are managed exclusively by MarkStale/ClearStale atomic
// operations to prevent accidental overwrite by the task domain.
func (s *MongoStorage) Update(ctx context.Context, t *model.Task) error {
	t.UpdatedAt = s.timeFn()

	filter, err := scopedChecked(ctx, updateFilter(t))
	if err != nil {
		return err
	}
	update := withQAGate(withoutGrant(bson.D{{Key: "$set", Value: taskSetDoc(t)}, nextRev()}, t), t)
	if t.PendingHostedStop || model.IsClosed(t.Status) {
		update = append(update, bson.E{Key: "$max", Value: bson.M{"hostedStopAt": t.UpdatedAt}})
	}

	result, err := s.coll.UpdateOne(ctx, filter, withTierMark(withLinkLog(update, t.PendingLinkLog), t.PendingTier))
	if err != nil {
		return fmt.Errorf("update task: %w", orFiledTwice(err))
	}
	if result.MatchedCount == 0 {
		return s.notUpdated(ctx, t)
	}
	t.Rev, t.PendingRev = readRev(t)+1, nil // nobody else wrote, so the stored counter is one up
	t.PendingHostedStop, t.PendingClaim = false, nil
	t.PendingTier = nil // stored: a later Update of the same object must not push it again
	return nil
}

// SoftDelete sets the deletedAt field on a task, excluding it from active queries.
func (s *MongoStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	filter := scoped(ctx, bson.D{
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
		return fmt.Errorf("soft delete task: %w", err)
	}
	if result.MatchedCount == 0 {
		return task.ErrTaskNotFound
	}
	return nil
}

// NextNumber atomically increments and returns the next task number for a project.
// Uses a separate counter collection with findOneAndUpdate + upsert to guarantee
// uniqueness even under concurrent requests.
func (s *MongoStorage) NextNumber(ctx context.Context, projectID bson.ObjectID) (int64, error) {
	// Not area-scoped: this is the counters collection (an upsert), and the
	// caller has already loaded the project through the scoped storage.
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
	})
	update := bson.D{{Key: "$inc", Value: bson.D{{Key: "counter", Value: 1}}}}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)

	var result struct {
		Counter int64 `bson:"counter"`
	}
	err := s.counterColl.FindOneAndUpdate(ctx, filter, update, opts).Decode(&result)
	if err != nil {
		return 0, fmt.Errorf("next task number: %w", err)
	}
	return result.Counter, nil
}
