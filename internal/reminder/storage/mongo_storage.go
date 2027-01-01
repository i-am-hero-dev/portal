// Package storage persists reminders in the "task_reminders" collection.
package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ reminder.Storage = (*MongoStorage)(nil)

// MongoStorage implements reminder.Storage.
type MongoStorage struct {
	coll *mongo.Collection
}

// NewMongoStorage creates the storage.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{coll: session.Collection("task_reminders")}
}

// Create inserts a reminder.
func (s *MongoStorage) Create(ctx context.Context, r *model.Reminder) error {
	res, err := s.coll.InsertOne(ctx, r)
	if mongo.IsDuplicateKeyError(err) {
		return reminder.ErrReminderExists
	}
	if err != nil {
		return fmt.Errorf("insert reminder: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		r.ID = oid
	}
	return nil
}

// tenantFilter scopes a filter to the context tenant and returns an error
// (instead of panicking like MustWithTenant, or silently dropping the scope
// like WithTenant) when no tenant is set — the waiter's activities call these
// methods and must neither crash the worker nor read other tenants' data.
func tenantFilter(ctx context.Context, f bson.D) (bson.D, error) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return nil, errors.New("reminder storage: tenant missing from context")
	}
	return append(bson.D{{Key: "tenantID", Value: tid}}, f...), nil
}

// FindByID loads a reminder of the context tenant.
func (s *MongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.Reminder, error) {
	filter, err := tenantFilter(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return nil, err
	}
	var r model.Reminder
	err = s.coll.FindOne(ctx, filter).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, reminder.ErrReminderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find reminder: %w", err)
	}
	return &r, nil
}

// FindByTask lists a task's reminders, oldest first.
func (s *MongoStorage) FindByTask(ctx context.Context, taskID bson.ObjectID) ([]*model.Reminder, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find reminders: %w", err)
	}
	out := []*model.Reminder{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode reminders: %w", err)
	}
	return out, nil
}

// SetEnabled turns a reminder on or off.
func (s *MongoStorage) SetEnabled(ctx context.Context, id bson.ObjectID, enabled bool) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "enabled", Value: enabled}}}})
	if err != nil {
		return fmt.Errorf("set reminder enabled: %w", err)
	}
	if res.MatchedCount == 0 {
		return reminder.ErrReminderNotFound
	}
	return nil
}

// Delete removes a reminder.
func (s *MongoStorage) Delete(ctx context.Context, id bson.ObjectID) error {
	res, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}))
	if err != nil {
		return fmt.Errorf("delete reminder: %w", err)
	}
	if res.DeletedCount == 0 {
		return reminder.ErrReminderNotFound
	}
	return nil
}

// keepSuccess matches every reminder but a one-time one that was already sent
// or started its session.
var keepSuccess = bson.E{Key: "$nor", Value: bson.A{bson.D{
	{Key: "at", Value: bson.D{{Key: "$exists", Value: true}}},
	{Key: "lastStatus", Value: bson.D{{Key: "$regex", Value: "^(" + regexp.QuoteMeta(model.StatusSent) + "|" + regexp.QuoteMeta(model.StatusStarted) + ")"}}},
}}}

// RecordRun stores the outcome of a firing; failCount counts consecutive
// failures. Two deliveries of a one-time reminder can overlap (a retry after a
// timeout): a skip that comes last does not replace the success of the other.
func (s *MongoStorage) RecordRun(ctx context.Context, id bson.ObjectID, at time.Time, status string, failed bool) error {
	filter, err := tenantFilter(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return err
	}
	if strings.HasPrefix(status, model.SkippedPrefix) {
		filter = append(filter, keepSuccess)
	}
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "lastRunAt", Value: at}, {Key: "lastStatus", Value: status}, {Key: "failCount", Value: 0}}}}
	if failed {
		update = bson.D{
			{Key: "$set", Value: bson.D{{Key: "lastRunAt", Value: at}, {Key: "lastStatus", Value: status}}},
			{Key: "$inc", Value: bson.D{{Key: "failCount", Value: 1}}},
		}
	}
	if _, err := s.coll.UpdateOne(ctx, filter, update); err != nil {
		return fmt.Errorf("record reminder run: %w", err)
	}
	return nil
}

// Disable turns a reminder off (one-time reminders after their run).
func (s *MongoStorage) Disable(ctx context.Context, id bson.ObjectID) error {
	filter, err := tenantFilter(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return err
	}
	if _, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "enabled", Value: false}}}}); err != nil {
		return fmt.Errorf("disable reminder: %w", err)
	}
	return nil
}

// FindAllEnabled returns enabled reminders across tenants (startup reconcile).
func (s *MongoStorage) FindAllEnabled(ctx context.Context) ([]*model.Reminder, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: "enabled", Value: true}})
	if err != nil {
		return nil, fmt.Errorf("find enabled reminders: %w", err)
	}
	out := []*model.Reminder{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode enabled reminders: %w", err)
	}
	return out, nil
}

// EnsureIndexes creates the per-task listing index and the reconcile index.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "enabled", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure reminder indexes: %w", err)
	}
	return nil
}
