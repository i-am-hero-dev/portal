package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// MoveBinding implements agentevent.Storage.
func (s *MongoStorage) MoveBinding(ctx context.Context, seen *model.Session, to *model.Binding, released time.Time) (bool, error) {
	filter := mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: seen.SessionID}, {Key: fieldTaskID, Value: seen.TaskID}, {Key: fieldBindID, Value: seen.BindID},
	})
	set, unset := bson.D{}, bson.D{}
	if to == nil {
		unset = bson.D{{Key: fieldTaskID, Value: ""}, {Key: fieldTaskKey, Value: ""}, {Key: fieldBindID, Value: ""}}
	} else {
		filter = append(filter, bson.E{Key: "closed", Value: bson.D{{Key: "$ne", Value: true}}})
		set = bson.D{{Key: fieldTaskID, Value: to.TaskID}, {Key: fieldTaskKey, Value: to.TaskKey}}
		if to.ID.IsZero() {
			unset = bson.D{{Key: fieldBindID, Value: ""}}
		} else {
			set = append(set, bson.E{Key: fieldBindID, Value: to.ID})
		}
	}
	if !released.IsZero() {
		set = append(set, bson.E{Key: "left", Value: leftClaim{TaskID: seen.TaskID, BindID: seen.BindID, At: released}})
	}
	res, err := s.sessions.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}, {Key: opUnset, Value: unset}})
	if err != nil {
		return false, fmt.Errorf("move session binding: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// SwitchInterval implements agentevent.IntervalStorage. There is no transaction,
// so it looks again after it opened the next one: a claim or the end of the session
// that came in between did not see it and would leave it open.
func (s *MongoStorage) SwitchInterval(ctx context.Context, sessionID string, sw *model.IntervalSwitch) error {
	if err := s.refuseTaken(ctx, sessionID); err != nil {
		return err
	}
	ctx, cancel := toTheEnd(ctx)
	defer cancel()
	if sw.End != nil {
		// All of this claim: two events at once may have opened it twice.
		ended := append(openOf(sessionID), noReview, bson.E{Key: fieldTaskID, Value: sw.End.TaskID}, bson.E{Key: fieldBindID, Value: sw.End.BindID})
		res, err := s.intervals.UpdateMany(ctx, mg.MustWithTenant(ctx, ended), bson.D{{Key: "$set", Value: bson.D{{Key: "to", Value: sw.At}}}})
		if err != nil {
			return fmt.Errorf("end a session interval: %w", err)
		}
		if res.MatchedCount == 0 {
			return nil
		}
	}
	if sw.Next == nil {
		return nil
	}
	first := bson.D{{Key: fieldTaskKey, Value: sw.Next.TaskKey}, {Key: "from", Value: sw.From}}
	if !sw.Next.ID.IsZero() {
		first = append(first, bson.E{Key: fieldBindID, Value: sw.Next.ID})
	}
	res, err := s.intervals.UpdateOne(ctx, mg.MustWithTenant(ctx, append(openOf(sessionID), bson.E{Key: fieldTaskID, Value: sw.Next.TaskID})),
		bson.D{{Key: "$setOnInsert", Value: first}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("open the next session interval: %w", err)
	}
	if id, ok := res.UpsertedID.(bson.ObjectID); ok {
		if err := s.endOvertaken(ctx, sessionID, id, sw.Next); err != nil {
			return err
		}
	}
	return s.keepTranscript(ctx, sessionID)
}

// endOvertaken ends the interval id of b when the session went on to something else before it was
// opened. It is not deleted: it may have answers by now. One that was ended meanwhile stays.
func (s *MongoStorage) endOvertaken(ctx context.Context, sessionID string, id bson.ObjectID, b *model.Binding) error {
	at, err := s.overtakenAt(ctx, sessionID, b)
	if err != nil || at == nil {
		return err
	}
	seen := &model.Interval{ID: id}
	if !b.ID.IsZero() {
		seen.BindID = &b.ID
	}
	if _, err := s.intervals.UpdateOne(ctx, openAs(ctx, seen), bson.D{{Key: "$set", Value: bson.D{{Key: "to", Value: *at}}}}); err != nil {
		return fmt.Errorf("end an overtaken session interval: %w", err)
	}
	return nil
}

// overtakenAt is when the session went on to something else than b, nil when it did not. The
// release of b is the earliest of such times, also when a claim or the end came before this look.
func (s *MongoStorage) overtakenAt(ctx context.Context, sessionID string, b *model.Binding) (*time.Time, error) {
	var row leftSession
	err := s.sessions.FindOne(ctx, mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}),
		options.FindOne().SetProjection(bson.D{{Key: fieldTaskID, Value: 1}, {Key: "closed", Value: 1}, {Key: "endedAt", Value: 1}, {Key: "left", Value: 1}})).Decode(&row)
	found := err == nil
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("find the session of an interval: %w", err)
	}
	var at *time.Time
	var newer model.Interval
	err = s.intervals.FindOne(ctx, mg.MustWithTenant(ctx, append(openOf(sessionID), noReview, bson.E{Key: fieldTaskID, Value: bson.D{{Key: "$ne", Value: b.TaskID}}},
		bson.E{Key: fieldBindID, Value: bson.D{{Key: "$gt", Value: b.ID}}})), options.FindOne().SetSort(bson.D{{Key: fieldBindID, Value: 1}})).Decode(&newer)
	switch {
	case err == nil:
		at = &newer.From
	case !errors.Is(err, mongo.ErrNoDocuments):
		return nil, fmt.Errorf("find a newer session interval: %w", err)
	case !found:
	case row.Closed && row.EndedAt != nil:
		at = row.EndedAt
	case row.Closed || !row.Bound() || *row.TaskID != b.TaskID:
		now := utc.Now()
		at = &now
	}
	if found && row.Left.of(b) && at != nil && row.Left.At.Before(*at) {
		return &row.Left.At, nil
	}
	return at, nil
}

// openOf matches the open intervals of a session.
func openOf(sessionID string) bson.D {
	return bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "to", Value: bson.D{{Key: opExists, Value: false}}}}
}

// openAs matches this one interval while it is open under the claim that was read.
func openAs(ctx context.Context, seen *model.Interval) bson.D {
	return mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: seen.ID}, {Key: "to", Value: nil}, {Key: fieldBindID, Value: seen.BindID}})
}
