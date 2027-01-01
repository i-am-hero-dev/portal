package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// AddQuestions appends questions and moves questionSeq in one update. It
// applies only while questionSeq is still prevSeq, so two askers who read
// the same task cannot hand out the same id (the second gets a conflict). w is what
// the answers that come with them do to the scenarios, stored in the same update.
func (s *MongoStorage) AddQuestions(ctx context.Context, taskID bson.ObjectID, prevSeq int, qs []model.Question, seq int, w *model.ScenarioWrite) error {
	seqFilter := any(prevSeq)
	if prevSeq == 0 {
		seqFilter = bson.D{{Key: "$in", Value: bson.A{0, nil}}} // never had questions
	}
	only, set, push := scenarioWrite(w)
	update := bson.D{
		{Key: "$set", Value: append(bson.D{{Key: "questionSeq", Value: seq}, {Key: "updatedAt", Value: s.timeFn()}}, set...)},
		{Key: opPush, Value: append(bson.D{{Key: "questions", Value: bson.D{{Key: opEach, Value: qs}}}}, push...)},
		{Key: opInc, Value: bson.D{{Key: fieldOpenQuestions, Value: openIn(qs)}, {Key: model.FieldRev, Value: 1}}},
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, append(bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "questionSeq", Value: seqFilter},
	}, only...)), update)
	if err != nil {
		return fmt.Errorf("add questions: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.Conflict("the task's questions changed meanwhile: try again")
	}
	return nil
}

// openIn counts the questions that wait for the owner: one recorded from a
// decision the owner already gave comes in answered, and one that is being
// sorted is counted only if it reaches the owner (SettleQuestionTriage).
func openIn(qs []model.Question) int {
	n := 0
	for i := range qs {
		if qs[i].WaitsForOwner() {
			n++
		}
	}
	return n
}

// AnswerQuestion stores the answer of one open question. The filter matches
// only while that question is still open, so a second answer (two tabs, a
// double click) gets a conflict instead of overwriting the first. A question
// that is being sorted or went back to its asker is not the owner's to answer. With w,
// what the answer does to the scenarios, it holds only while they are as w read them.
func (s *MongoStorage) AnswerQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer, with string, at time.Time, w *model.ScenarioWrite) error {
	return s.storeAnswer(ctx, taskID, qid, answer, with, at, w, nil)
}

// CloseCancelledQuestion answers one open question as moot, only while the task is still
// cancelled for this reason: reopened since it was read, its question is the owner's again.
func (s *MongoStorage) CloseCancelledQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer, reason string, at time.Time) error {
	why := any(reason)
	if reason == "" {
		why = bson.D{{Key: "$in", Value: bson.A{"", nil}}} // an old cancel stored none
	}
	return s.storeAnswer(ctx, taskID, qid, answer, model.AnswerMoot, at, nil, bson.D{
		{Key: "status", Value: model.StatusCancelled}, {Key: "cancelReason", Value: why},
	})
}

// CloseSplitOffer answers one open question as moot, only while the task is not cancelled:
// what a cancel closes gets its reason (CloseCancelledQuestion), the rest stays open.
func (s *MongoStorage) CloseSplitOffer(ctx context.Context, taskID bson.ObjectID, qid, answer string, at time.Time) error {
	return s.storeAnswer(ctx, taskID, qid, answer, model.AnswerMoot, at, nil, bson.D{
		{Key: "status", Value: bson.D{{Key: "$ne", Value: model.StatusCancelled}}},
	})
}

// CloseMergeQuestion answers one open question as moot because the pull request it asks to
// merge was merged. An answer that came first stays: then it is a conflict. So is a task
// that was cancelled: its questions are not for a merge to end.
func (s *MongoStorage) CloseMergeQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer string, at time.Time) error {
	return s.CloseSplitOffer(ctx, taskID, qid, answer, at)
}

var _ task.UnneededCloser = (*MongoStorage)(nil)

// CloseUnneeded answers one open question as moot because two models found it no longer
// needed. An answer that came first stays, and so does a cancel: then it is a conflict.
func (s *MongoStorage) CloseUnneeded(ctx context.Context, taskID bson.ObjectID, qid string, a *model.SettledAnswer, at time.Time) error {
	return s.storeAnswer(ctx, taskID, qid, a.Answer, model.AnswerMoot, at, nil,
		bson.D{{Key: "status", Value: bson.D{{Key: "$ne", Value: model.StatusCancelled}}}},
		bson.E{Key: "questions.$.recordedBy", Value: a.By}, bson.E{Key: "questions.$.positions", Value: a.Positions})
}

// SettleQuestion is AnswerQuestion for an answer that an agent records. What backs it
// is stored in the same write.
func (s *MongoStorage) SettleQuestion(ctx context.Context, taskID bson.ObjectID, qid string, a *model.SettledAnswer, with string, at time.Time, w *model.ScenarioWrite) error {
	more := []bson.E{{Key: "questions.$.recordedBy", Value: a.By}}
	if a.Kind != "" {
		more = append(more, bson.E{Key: "questions.$.kind", Value: a.Kind})
	}
	if len(a.Positions) > 0 {
		more = append(more, bson.E{Key: "questions.$.positions", Value: a.Positions})
	}
	return s.storeAnswer(ctx, taskID, qid, a.Answer, with, at, w, nil, more...)
}

// storeAnswer writes only while the task also matches while.
func (s *MongoStorage) storeAnswer(ctx context.Context, taskID bson.ObjectID, qid, answer, with string, at time.Time, w *model.ScenarioWrite, while bson.D, more ...bson.E) error {
	only, set, push := scenarioWrite(w)
	only = append(only, while...)
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, append(bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "questions", Value: bson.D{{Key: opElemMatch, Value: bson.D{
			{Key: "id", Value: qid}, {Key: "answeredAt", Value: nil},
			{Key: "triage.state", Value: bson.D{{Key: "$nin", Value: bson.A{model.TriagePending, model.TriageReturned}}}},
		}}}},
	}, only...)), append(bson.D{
		{Key: "$set", Value: append(bson.D{
			{Key: "questions.$.answer", Value: answer},
			{Key: "questions.$.answeredWith", Value: with},
			{Key: "questions.$.answeredAt", Value: at},
			{Key: "updatedAt", Value: s.timeFn()},
		}, append(more, set...)...)},
		// The filter matched only while the question was counted, so this is
		// exactly one fewer.
		{Key: opInc, Value: bson.D{{Key: fieldOpenQuestions, Value: -1}, {Key: model.FieldRev, Value: 1}}},
	}, pushed(push)...))
	if err != nil {
		return fmt.Errorf("answer question: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.Conflict("this question is already answered, not with you or gone, or the task changed meanwhile: reload it")
	}
	return nil
}

// opElemMatch matches one array element against several conditions.
const opElemMatch = "$elemMatch"

// opInc is the Mongo $inc operator.
const opInc = "$inc"

// fieldOpenQuestions is the count of a task's questions that wait for the
// owner, kept beside the questions array by the writes that change it (ask,
// answer, the end of a triage).
// It lets the nav badge and the questions list read only the tasks that
// have an open question, through a partial index, instead of every task.
const fieldOpenQuestions = "openQuestions"

// hasOpenQuestion matches a task with at least one unanswered question.
func hasOpenQuestion() bson.E {
	return bson.E{Key: fieldOpenQuestions, Value: bson.D{{Key: "$gt", Value: 0}}}
}

// maxOpenQuestionTasks caps the list of tasks with open questions: past it the owner
// has a different problem than a long list.
const maxOpenQuestionTasks = 200

// ListWithOpenQuestions returns the tasks that have at least one open
// question, most recently changed first.
func (s *MongoStorage) ListWithOpenQuestions(ctx context.Context) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		hasOpenQuestion(),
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
			hasOpenQuestion(),
		})}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: nil}, {Key: "n", Value: bson.D{{Key: "$sum", Value: "$" + fieldOpenQuestions}}}}}},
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
