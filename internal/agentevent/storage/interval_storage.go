package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

var _ agentevent.IntervalStorage = (*MongoStorage)(nil)

// BindInterval makes the open interval of the session be the one of b. Two
// steps, no transaction: closing other tasks' intervals is idempotent and
// opening is an upsert on (session, task, still open), so a retry or a
// race between two events converges to the same state.
func (s *MongoStorage) BindInterval(ctx context.Context, sessionID string, b model.Binding, at time.Time) error {
	open := bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "to", Value: bson.D{{Key: opExists, Value: false}}}}
	closeOthers := append(bson.D{}, open...)
	closeOthers = append(closeOthers, bson.E{Key: fieldTaskID, Value: bson.D{{Key: "$ne", Value: b.TaskID}}})
	if _, err := s.intervals.UpdateMany(ctx, mg.MustWithTenant(ctx, closeOthers),
		bson.D{{Key: "$set", Value: bson.D{{Key: "to", Value: at}}}}); err != nil {
		return fmt.Errorf("close other session intervals: %w", err)
	}
	filter := mg.MustWithTenant(ctx, append(append(bson.D{}, open...), bson.E{Key: fieldTaskID, Value: b.TaskID}))
	update := bson.D{{Key: "$setOnInsert", Value: bson.D{
		{Key: fieldTaskKey, Value: b.TaskKey}, {Key: "from", Value: at},
	}}}
	if _, err := s.intervals.UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("open session interval: %w", err)
	}
	// A transcript uploaded before the claim carries an expireAt; a linked
	// session is kept for good. No transcript yet: nothing matches.
	keep := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	if _, err := s.transcripts.UpdateOne(ctx, keep, bson.D{{Key: "$unset", Value: bson.D{{Key: fieldExpireAt, Value: ""}}}}); err != nil {
		return fmt.Errorf("keep session transcript: %w", err)
	}
	return nil
}

// CloseIntervals ends the session's open intervals.
func (s *MongoStorage) CloseIntervals(ctx context.Context, sessionID string, at time.Time) error {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSessionID, Value: sessionID}, {Key: "to", Value: bson.D{{Key: opExists, Value: false}}},
	})
	if _, err := s.intervals.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "to", Value: at}}}}); err != nil {
		return fmt.Errorf("close session intervals: %w", err)
	}
	return nil
}

// IntervalsForSession returns the session's intervals, oldest first.
func (s *MongoStorage) IntervalsForSession(ctx context.Context, sessionID string) ([]model.Interval, error) {
	return s.findIntervals(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
}

// IntervalsForTask returns the task's intervals, oldest first.
func (s *MongoStorage) IntervalsForTask(ctx context.Context, taskID bson.ObjectID) ([]model.Interval, error) {
	return s.findIntervals(ctx, bson.D{{Key: fieldTaskID, Value: taskID}})
}

func (s *MongoStorage) findIntervals(ctx context.Context, filter bson.D) ([]model.Interval, error) {
	cur, err := s.intervals.Find(ctx, mg.MustWithTenant(ctx, filter), options.Find().SetSort(bson.D{{Key: "from", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find session intervals: %w", err)
	}
	var out []model.Interval
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode session intervals: %w", err)
	}
	return out, nil
}
