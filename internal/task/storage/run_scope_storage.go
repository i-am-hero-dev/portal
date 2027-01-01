package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// SetRunScope replaces the task's run scope (HERO-286); empty clears it.
func (s *MongoStorage) SetRunScope(ctx context.Context, taskID bson.ObjectID, scope []model.RunScopeEntry) error {
	upd := bson.D{{Key: "$unset", Value: bson.D{{Key: "runScope", Value: ""}}}}
	if len(scope) > 0 {
		upd = bson.D{{Key: "$set", Value: bson.D{{Key: "runScope", Value: scope}}}}
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}), upd)
	if err != nil {
		return fmt.Errorf("set run scope: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("task not found")
	}
	return nil
}

// SetRunApproval stores the owner's yes to the task's template (HERO-286).
func (s *MongoStorage) SetRunApproval(ctx context.Context, taskID bson.ObjectID, a *model.RunApproval) error {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "runApproval", Value: a}}}})
	if err != nil {
		return fmt.Errorf("set run approval: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("task not found")
	}
	return nil
}

// FindScheduledRuns lists the tenant's open repeating tasks with a template
// the person behind the request approved, whose defer date has come (HERO-286): candidates for a
// run started by the schedule. Availability (dependencies, paused
// contexts) and the template itself are checked by the caller.
func (s *MongoStorage) FindScheduledRuns(ctx context.Context, now time.Time, limit int64) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: model.StatusTodo},
		{Key: "repeat", Value: bson.D{{Key: "$ne", Value: nil}}},
		{Key: "runApproval", Value: bson.D{{Key: "$ne", Value: nil}}},
		approvedBy(ctx),
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "deferUntil", Value: nil}},
			bson.D{{Key: "deferUntil", Value: bson.D{{Key: "$lte", Value: now}}}},
		}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetLimit(limit).SetSort(bson.D{{Key: "deferUntil", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find scheduled runs: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode scheduled runs: %w", err)
	}
	return out, nil
}

// approvedBy matches the approvals of the person behind the request. One that
// names nobody is the person's whose tenant it is.
func approvedBy(ctx context.Context) bson.E {
	tid := tenant.MustGet(ctx)
	me := actor.OwnerOr(ctx, tid)
	if me == tid {
		return bson.E{Key: "runApproval.by", Value: bson.D{{Key: "$in", Value: bson.A{me, nil, ""}}}}
	}
	return bson.E{Key: "runApproval.by", Value: me}
}
