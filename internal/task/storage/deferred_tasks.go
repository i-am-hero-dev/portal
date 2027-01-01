package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

var _ interface {
	FindDeferredInProject(context.Context, bson.ObjectID, time.Time, int) ([]*model.Task, error)
} = (*MongoStorage)(nil)

// FindDeferredInProject returns up to limit open tasks of the project that are
// hidden until a moment after now, the next one to come back first, subtasks
// included. Parked (someday) tasks are left out: they wait for a decision and
// not for a date. Only the fields the project page shows are read.
func (s *MongoStorage) FindDeferredInProject(ctx context.Context, projectID bson.ObjectID, now time.Time, limit int) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: append(model.ClosedStatuses(), model.StatusSomeday)}}},
		{Key: deferUntilField, Value: bson.D{{Key: "$gt", Value: now}}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().
		SetProjection(bson.D{{Key: "key", Value: 1}, {Key: titleField, Value: 1}, {Key: deferUntilField, Value: 1}, {Key: deferReasonField, Value: 1}}).
		SetSort(bson.D{{Key: deferUntilField, Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find deferred tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deferred tasks: %w", err)
	}
	return out, nil
}

// DeferredChecks lists the check tasks whose defer date is after now, by tenant
// and id only. It spans tenants: the hub plans their messages when it starts.
// The caller reads each task itself, so closed ones do no harm.
func (s *MongoStorage) DeferredChecks(ctx context.Context, now time.Time) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, bson.D{
		{Key: linkKindField, Value: model.LinkChecks},
		{Key: deferUntilField, Value: bson.D{{Key: "$gt", Value: now}}},
		{Key: "deletedAt", Value: nil},
	}, options.Find().SetProjection(bson.D{{Key: "tenantID", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find deferred check tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deferred check tasks: %w", err)
	}
	return out, nil
}
