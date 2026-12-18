package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// AddQuestions appends questions and moves questionSeq in one update. It
// applies only while questionSeq is still prevSeq, so two askers who read
// the same task cannot hand out the same id (the second gets a conflict).
func (s *MongoStorage) AddQuestions(ctx context.Context, taskID bson.ObjectID, prevSeq int, qs []model.Question, seq int) error {
	seqFilter := any(prevSeq)
	if prevSeq == 0 {
		seqFilter = bson.D{{Key: "$in", Value: bson.A{0, nil}}} // never had questions
	}
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: "questionSeq", Value: seq}, {Key: "updatedAt", Value: s.timeFn()}}},
		{Key: opPush, Value: bson.D{{Key: "questions", Value: bson.D{{Key: opEach, Value: qs}}}}},
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "questionSeq", Value: seqFilter},
	}), update)
	if err != nil {
		return fmt.Errorf("add questions: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.Conflict("the task's questions changed meanwhile: try again")
	}
	return nil
}

// AnswerQuestion stores the answer of one open question. The filter matches
// only while that question is still open, so a second answer (two tabs, a
// double click) gets a conflict instead of overwriting the first.
func (s *MongoStorage) AnswerQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer, with string, at time.Time) error {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "questions", Value: bson.D{{Key: opElemMatch, Value: bson.D{{Key: "id", Value: qid}, {Key: "answeredAt", Value: nil}}}}},
	}), bson.D{{Key: "$set", Value: bson.D{
		{Key: "questions.$.answer", Value: answer},
		{Key: "questions.$.answeredWith", Value: with},
		{Key: "questions.$.answeredAt", Value: at},
		{Key: "updatedAt", Value: s.timeFn()},
	}}})
	if err != nil {
		return fmt.Errorf("answer question: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.Conflict("this question is already answered or gone: reload the task")
	}
	return nil
}

// opElemMatch matches one array element against several conditions.
const opElemMatch = "$elemMatch"

// openQuestion matches a task with at least one unanswered question.
func openQuestion() bson.E {
	return bson.E{Key: "questions", Value: bson.D{{Key: opElemMatch, Value: bson.D{{Key: "answeredAt", Value: nil}}}}}
}

// maxOpenQuestionTasks caps the list of tasks with open questions: past it the owner has a
// different problem than a long list.
const maxOpenQuestionTasks = 200

// ListWithOpenQuestions returns the tasks that have at least one open
// question, most recently changed first.
func (s *MongoStorage) ListWithOpenQuestions(ctx context.Context) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		openQuestion(),
	}), options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(maxOpenQuestionTasks))
	if err != nil {
		return nil, fmt.Errorf("list open questions: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode open questions: %w", err)
	}
	return out, nil
}

// CountOpenQuestions counts open questions over all tasks (the nav badge).
func (s *MongoStorage) CountOpenQuestions(ctx context.Context) (int, error) {
	cur, err := s.coll.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: scoped(ctx, bson.D{
			{Key: "deletedAt", Value: nil},
			openQuestion(),
		})}},
		bson.D{{Key: "$unwind", Value: "$questions"}},
		bson.D{{Key: "$match", Value: bson.D{{Key: "questions.answeredAt", Value: nil}}}},
		bson.D{{Key: "$count", Value: "n"}},
	})
	if err != nil {
		return 0, fmt.Errorf("count open questions: %w", err)
	}
	var rows []struct {
		N int `bson:"n"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return 0, fmt.Errorf("decode question count: %w", err)
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].N, nil
}
