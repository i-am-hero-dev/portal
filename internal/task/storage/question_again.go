package storage

import (
	"context"
	"fmt"
	"strconv"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// AddAskedAgain appends q, a question asked again, only while the task is not deleted,
// done or cancelled, its questionSeq is still prevSeq, no question asks the same one again
// and it has fewer than MaxQuestions. False: one of these did not hold.
func (s *MongoStorage) AddAskedAgain(ctx context.Context, taskID bson.ObjectID, prevSeq int, q *model.Question) (bool, error) {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "questionSeq", Value: prevSeq},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{model.StatusDone, model.StatusCancelled}}}},
		{Key: "questions.asksAgain", Value: bson.D{{Key: "$ne", Value: q.AsksAgain}}},
		{Key: "questions." + strconv.Itoa(model.MaxQuestions-1), Value: bson.D{{Key: "$exists", Value: false}}},
	}), bson.D{
		{Key: "$set", Value: bson.D{{Key: "questionSeq", Value: prevSeq + 1}, {Key: "updatedAt", Value: s.timeFn()}}},
		{Key: opPush, Value: bson.D{{Key: "questions", Value: q}}},
		{Key: opInc, Value: bson.D{{Key: fieldOpenQuestions, Value: 1}, {Key: model.FieldRev, Value: 1}}},
	})
	if err != nil {
		return false, fmt.Errorf("ask a question again: %w", err)
	}
	return res.MatchedCount == 1, nil
}
