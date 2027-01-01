package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// fieldBindID is the claim that a binding or an interval is of, see model.Binding.
const fieldBindID = "bindID"

// EndBinding takes the session off the task, as long as it is bound to it by the claim that
// seen has: one that claimed the task again since then keeps its new binding.
func (s *MongoStorage) EndBinding(ctx context.Context, seen *model.Session, taskID bson.ObjectID) error {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: seen.SessionID}, {Key: fieldTaskID, Value: taskID}, {Key: fieldBindID, Value: seen.BindID}})
	update := bson.D{{Key: opUnset, Value: bson.D{{Key: fieldTaskID, Value: ""}, {Key: fieldTaskKey, Value: ""}, {Key: fieldBindID, Value: ""}}}}
	if _, err := s.sessions.UpdateOne(ctx, filter, update); err != nil {
		return fmt.Errorf("end a session binding: %w", err)
	}
	return nil
}

// EndInterval closes this one interval, with the same condition as EndBinding.
func (s *MongoStorage) EndInterval(ctx context.Context, seen *model.Interval, at time.Time) error {
	if _, err := s.intervals.UpdateOne(ctx, openAs(ctx, seen), bson.D{{Key: "$set", Value: bson.D{{Key: "to", Value: at}}}}); err != nil {
		return fmt.Errorf("end a session interval: %w", err)
	}
	return nil
}
