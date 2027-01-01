package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// ListWithReturnedQuestions returns the unfinished tasks that have a question
// the sorting sent back to its asker, most recently changed first, with only
// the fields the owner's list shows.
func (s *MongoStorage) ListWithReturnedQuestions(ctx context.Context) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: model.ClosedStatuses()}}},
		{Key: fieldTriageState, Value: model.TriageReturned},
	}), options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(maxOpenQuestionTasks).
		SetProjection(bson.D{{Key: "key", Value: 1}, {Key: titleField, Value: 1}, {Key: fieldQuestions, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list returned questions: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode returned questions: %w", err)
	}
	return out, nil
}

// TakeReturnedQuestion moves a returned question to the owner and counts it as
// open in the same write. It reports false when the question is not returned
// (any more) or the task is closed, so a second press counts nothing twice.
func (s *MongoStorage) TakeReturnedQuestion(ctx context.Context, taskID bson.ObjectID, qid string, at time.Time) (bool, error) {
	filter, err := scopedChecked(ctx, questionInState(taskID, qid, model.TriageReturned))
	if err != nil {
		return false, err
	}
	// A task closed at the same moment must not keep an open question.
	filter = append(filter, bson.E{Key: "status", Value: bson.D{{Key: "$nin", Value: model.ClosedStatuses()}}})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "questions.$.triage.state", Value: model.TriageOwner},
			{Key: "questions.$.triage.takenAt", Value: at},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
		{Key: opInc, Value: bson.D{{Key: fieldOpenQuestions, Value: 1}, {Key: model.FieldRev, Value: 1}}},
	})
	if err != nil {
		return false, fmt.Errorf("take returned question: %w", err)
	}
	return res.MatchedCount > 0, nil
}
