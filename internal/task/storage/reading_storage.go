package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

const (
	readingField        = "reading"
	fieldReadingID      = "reading.id"
	fieldReadingOutcome = "reading.outcome"
	fieldReadingExpires = "reading.expiresAt"
	fieldReadingAnswer  = "reading.answer"
	fieldSentBack       = "reading.sentBack"
	fieldReadingText    = "reading.text"
	fieldReadingEnded   = "reading.ended"
	fieldNoReader       = "reading.noReader"
	firstHandOutField   = "firstHandOut"
)

var _ task.ReadingStorage = (*MongoStorage)(nil)

// SetReading implements task.ReadingStorage. A reading of another text is
// replaced, also while it runs: nobody needs its answer any more.
func (s *MongoStorage) SetReading(ctx context.Context, t *model.Task, r *model.Reading, now time.Time) (bool, error) {
	filter := append(openTask(t.ID), atRev(t.Rev))
	if before := t.Reading; before == nil {
		filter = append(filter, bson.E{Key: readingField, Value: nil})
	} else {
		// r was made from what the caller saw: an answer that came since is not lost.
		filter = append(filter, bson.E{Key: fieldReadingID, Value: before.ID}, seenAnswer(before), bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: "reading.hash", Value: bson.D{{Key: "$ne", Value: r.Hash}}}},
			bson.D{{Key: fieldReadingOutcome, Value: nil}, {Key: fieldReadingExpires, Value: bson.D{{Key: opLte, Value: now}}}},
		}})
	}
	return s.updateMatched(ctx, "set reading", filter, mongo.Pipeline{
		{{Key: "$set", Value: bson.D{{Key: readingField, Value: bson.D{{Key: "$literal", Value: r}}}}}},
		// The text that a session settles is another one now, so its step is over.
		{{Key: "$set", Value: bson.D{{Key: lastEndField, Value: bson.D{{Key: opCond, Value: bson.A{
			bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldAssignmentSettle, false}}},
			keepEndUnlessExpired(model.EndTextSettled, now), exprLastEnd,
		}}}}}}},
		{{Key: "$set", Value: bson.D{{Key: assignmentField, Value: bson.D{{Key: "$cond", Value: bson.A{
			bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldAssignmentSettle, false}}}, "$$REMOVE", "$" + assignmentField,
		}}}}}}},
	})
}

// seenAnswer matches the reading while its outcome, and a back saved on it, are as in r.
func seenAnswer(r *model.Reading) bson.E {
	var outcome, back any // nil matches a missing field
	if r.Outcome != "" {
		outcome = r.Outcome
	}
	if r.SentBack {
		back = true
	}
	return bson.E{Key: "$and", Value: bson.A{bson.D{{Key: fieldReadingOutcome, Value: outcome}, {Key: fieldSentBack, Value: back}}}}
}

// unread matches the reading with this id while it has no outcome.
func unread(taskID, id bson.ObjectID, more ...bson.E) bson.D {
	return append(bson.D{{Key: "_id", Value: taskID}, {Key: fieldReadingID, Value: id}, {Key: fieldReadingOutcome, Value: nil}}, more...)
}

// SaveAnswer implements task.ReadingStorage.
func (s *MongoStorage) SaveAnswer(ctx context.Context, taskID, id bson.ObjectID, sessionID string, a *model.ReadingAnswer) (bool, error) {
	set := bson.D{{Key: fieldReadingAnswer, Value: a}}
	if a.Outcome == model.ReadingBack {
		set = append(set, bson.E{Key: fieldSentBack, Value: true})
	}
	return s.updateMatched(ctx, "save the answer of a reading",
		unread(taskID, id, bson.E{Key: "reading.sessionID", Value: sessionID}, bson.E{Key: fieldReadingAnswer, Value: nil}, bson.E{Key: fieldReadingEnded, Value: nil}),
		bson.D{{Key: "$set", Value: set}})
}

// PublishAnswer implements task.ReadingStorage.
func (s *MongoStorage) PublishAnswer(ctx context.Context, taskID, id bson.ObjectID, outcome string, now time.Time) (bool, error) {
	return s.updateMatched(ctx, "publish the answer of a reading",
		unread(taskID, id, bson.E{Key: "reading.answer.outcome", Value: outcome}, bson.E{Key: fieldReadingEnded, Value: nil}),
		bson.D{
			{Key: "$set", Value: bson.D{{Key: fieldReadingOutcome, Value: outcome}, {Key: "reading.answeredAt", Value: now}}},
			{Key: opUnset, Value: bson.D{{Key: fieldReadingAnswer, Value: ""}, {Key: fieldReadingText, Value: ""}}},
		})
}

// ExpireReading implements task.ReadingStorage.
func (s *MongoStorage) ExpireReading(ctx context.Context, taskID, id bson.ObjectID, now time.Time) (bool, error) {
	return s.updateMatched(ctx, "expire reading",
		unread(taskID, id, bson.E{Key: fieldReadingExpires, Value: bson.D{{Key: "$gt", Value: now}}}, bson.E{Key: fieldReadingAnswer, Value: nil}),
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldReadingExpires, Value: now}}}})
}

// EndReading implements task.ReadingStorage.
func (s *MongoStorage) EndReading(ctx context.Context, taskID, id bson.ObjectID, why string, noReader bool, now time.Time) (bool, error) {
	return s.updateMatched(ctx, "end reading", unread(taskID, id), bson.D{
		{Key: "$set", Value: bson.D{{Key: fieldReadingExpires, Value: now}, {Key: fieldReadingEnded, Value: why}, {Key: fieldNoReader, Value: noReader}}},
		{Key: opUnset, Value: bson.D{{Key: fieldReadingText, Value: ""}, {Key: fieldReadingAnswer, Value: ""}}},
	})
}

// FindNoReader implements task.ReadingStorage.
func (s *MongoStorage) FindNoReader(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error) {
	return s.findRead(ctx, projectID, bson.E{Key: fieldNoReader, Value: true})
}

// FindReadBefore implements task.ReadingStorage.
func (s *MongoStorage) FindReadBefore(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error) {
	return s.findRead(ctx, projectID, bson.E{Key: "$and", Value: bson.A{
		bson.D{{Key: firstHandOutField, Value: nil}},
		bson.D{{Key: "$or", Value: bson.A{bson.D{{Key: fieldReadingOutcome, Value: bson.D{{Key: "$ne", Value: nil}}}}, bson.D{{Key: fieldSentBack, Value: true}}}}},
	}})
}

// findRead finds the open tasks of the project by their reading.
func (s *MongoStorage) findRead(ctx context.Context, projectID bson.ObjectID, reading bson.E) ([]model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "deletedAt", Value: nil}, isOpen(), reading}))
	if err != nil {
		return nil, fmt.Errorf("find the tasks by their reading: %w", err)
	}
	var out []model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read the tasks found by their reading: %w", err)
	}
	return out, nil
}

// SetReaders implements task.ReadingStorage.
func (s *MongoStorage) SetReaders(ctx context.Context, taskID, id bson.ObjectID, kinds []string, at *time.Time) (bool, error) {
	set := bson.D{{Key: "reading.readers", Value: kinds}}
	if at != nil {
		set = append(set, bson.E{Key: "reading.readableAt", Value: *at})
	}
	return s.updateMatched(ctx, "set the readers", unread(taskID, id, bson.E{Key: fieldNoReader, Value: true}), bson.D{{Key: "$set", Value: set}})
}

// SetFirstHandOut implements task.ReadingStorage.
func (s *MongoStorage) SetFirstHandOut(ctx context.Context, taskID bson.ObjectID, h *model.HandedOut) (bool, error) {
	return s.updateMatched(ctx, "set the first hand-out",
		bson.D{{Key: "_id", Value: taskID}, {Key: firstHandOutField, Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: firstHandOutField, Value: h}}}})
}
