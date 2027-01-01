package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// fieldTriageState is the triage state of a task's questions.
const fieldTriageState = "questions.triage.state"

// fieldQuestions is the array of a task's questions.
const fieldQuestions = "questions"

// questionInState matches a live task whose question qid is unanswered and in
// that triage state.
func questionInState(taskID bson.ObjectID, qid, state string) bson.D {
	return bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: fieldQuestions, Value: bson.D{{Key: opElemMatch, Value: bson.D{
			{Key: "id", Value: qid}, {Key: "answeredAt", Value: nil}, {Key: "triage.state", Value: state},
		}}}},
	}
}

// SettleQuestionTriage ends the triage of one question and reports whether
// this call did it. It applies only while the question is still pending, so a
// late or repeated result never overrides an earlier one. A question that ends
// with the owner is counted as open in the same write.
func (s *MongoStorage) SettleQuestionTriage(ctx context.Context, taskID bson.ObjectID, qid string, to *model.QuestionTriage) (bool, error) {
	filter, err := scopedChecked(ctx, questionInState(taskID, qid, model.TriagePending))
	if err != nil {
		return false, err
	}
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "questions.$.triage", Value: to}, {Key: "updatedAt", Value: s.timeFn()}}}}
	if to.State == model.TriageOwner {
		update = append(update, bson.E{Key: opInc, Value: bson.D{{Key: fieldOpenQuestions, Value: 1}, {Key: model.FieldRev, Value: 1}}})
	} else {
		update = append(update, nextRev())
	}
	res, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, fmt.Errorf("settle question triage: %w", err)
	}
	return res.MatchedCount > 0, nil
}

// StaleTriage is a question whose triage never ended.
type StaleTriage struct {
	TenantID   string
	TaskID     bson.ObjectID
	QuestionID string
}

// maxStaleTriage caps one pass; the next one takes the rest.
const maxStaleTriage = 200

// StaleTriages lists the questions asked before the cutoff that are still
// being sorted. It spans tenants (the sweep has none) and returns only ids.
func (s *MongoStorage) StaleTriages(ctx context.Context, before time.Time) ([]StaleTriage, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: fieldTriageState, Value: model.TriagePending}, {Key: "deletedAt", Value: nil}},
		options.Find().SetLimit(maxStaleTriage).SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "questions", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list stale triages: %w", err)
	}
	var docs []model.Task
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode stale triages: %w", err)
	}
	var out []StaleTriage
	for i := range docs {
		for j := range docs[i].Questions {
			if q := &docs[i].Questions[j]; q.InTriage() && q.AskedAt.Before(before) {
				out = append(out, StaleTriage{TenantID: docs[i].TenantID, TaskID: docs[i].ID, QuestionID: q.ID})
			}
		}
	}
	return out, nil
}
