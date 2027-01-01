package storage

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// AddGapQuestion adds q, the question about a gap that an epic QA round found, in one
// update that holds only while the epic is not deleted, its questionSeq is still prevSeq,
// no question has q.Gap and it has fewer than MaxQuestions. It moves questionSeq, the count
// of open questions and rev with it. False: one of these did not hold; the caller reads the
// epic again to learn which.
func (s *MongoStorage) AddGapQuestion(ctx context.Context, epicID bson.ObjectID, prevSeq int, q *model.Question) (bool, error) {
	seq := any(prevSeq)
	if prevSeq == 0 {
		seq = bson.D{{Key: "$in", Value: bson.A{0, nil}}} // never had questions
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: epicID}, {Key: "deletedAt", Value: nil}, {Key: "questionSeq", Value: seq},
		{Key: "questions.gap", Value: bson.D{{Key: "$ne", Value: q.Gap}}},
		{Key: "questions." + strconv.Itoa(model.MaxQuestions-1), Value: bson.D{{Key: "$exists", Value: false}}},
	}), bson.D{
		{Key: "$set", Value: bson.D{{Key: "questionSeq", Value: prevSeq + 1}, {Key: "updatedAt", Value: s.timeFn()}}},
		{Key: opPush, Value: bson.D{{Key: "questions", Value: q}}},
		{Key: opInc, Value: bson.D{{Key: fieldOpenQuestions, Value: openIn([]model.Question{*q})}, {Key: model.FieldRev, Value: 1}}},
	})
	if err != nil {
		return false, fmt.Errorf("add the question of a gap: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// FindByIDWithDeleted is the task of the tenant in ctx, a deleted one too.
// The filing of a QA round reads the epic so: a deleted epic is a permanent answer.
func (s *MongoStorage) FindByIDWithDeleted(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
	var t model.Task
	err := s.coll.FindOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: id}})).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, task.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find a task, also a deleted one: %w", err)
	}
	return &t, nil
}
