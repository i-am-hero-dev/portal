package storage

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// waitBatch keeps each read below in one database command for any real list.
const waitBatch = 4096

// FindReviewVerdicts reads the verdicts and the reported commits of many tasks in
// one query, oldest first by decision, without any text and without imported verdicts.
func (s *CommentMongoStorage) FindReviewVerdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}},
		{Key: "deletedAt", Value: nil},
		{Key: "type", Value: inCommentTypes(model.CommentReview, model.CommentReport)},
	})
	opts := options.Find().SetBatchSize(waitBatch).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}).
		SetProjection(bson.D{
			{Key: "taskID", Value: 1}, {Key: "authorID", Value: 1}, {Key: "authorType", Value: 1}, {Key: "review.verdict", Value: 1}, {Key: "review.sha", Value: 1}, {Key: "review.reviewerUnknown", Value: 1}, {Key: "review.late", Value: 1}, {Key: "review.takesBack", Value: 1}, {Key: "review.noSecondOpinion", Value: 1}, {Key: "review.waitsFor", Value: 1}, {Key: "review.report", Value: 1}, {Key: "mergedFrom", Value: 1}, {Key: "review.decidedAt", Value: 1},
			{Key: "report.commits.sha", Value: 1}, {Key: "report.state", Value: 1}, {Key: fieldCreatedAt, Value: 1},
		})
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find verdicts: %w", err)
	}
	var out []*model.Comment
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode verdicts: %w", err)
	}
	out = slices.DeleteFunc(out, (*model.Comment).ImportedVerdict)
	model.ByDecision(out)
	return out, nil
}

// FindDecisions reads the comments of type decision of many tasks in one query, oldest first,
// and the reviews: one of them can be a position of a question.
func (s *CommentMongoStorage) FindDecisions(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}},
		{Key: "deletedAt", Value: nil},
		{Key: "type", Value: bson.D{{Key: "$in", Value: bson.A{model.CommentDecision, model.CommentReview}}}},
	})
	opts := options.Find().SetBatchSize(waitBatch).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}).
		SetProjection(project([]string{"taskID", "type", "authorID", "authorType", "authorName", "mergedFrom", "body", fieldCreatedAt}, 1))
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find decisions: %w", err)
	}
	var out []*model.Comment
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode decisions: %w", err)
	}
	return out, nil
}

// FindStandingFields reads what the standing of these tasks needs besides their
// comments, without any text a person wrote but the scenarios.
func (s *MongoStorage) FindStandingFields(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}, {Key: "deletedAt", Value: nil}})
	fields := []string{
		"updatedAt", "questions.id", "questions.answeredAt", "questions.ref", "questions.triage",
		"scenarios.id", "scenarios.tag", "scenarios.text", "scenarios.updatedAt",
		"prodChecks.scenarioID", "prodChecks.url", "prodChecks.at", "prodChecks.pass",
		"verdicts.id", "verdicts.verdict", "lastAnswers.id", "lastAnswers.result",
	}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(project(fields, 1)).SetBatchSize(waitBatch))
	if err != nil {
		return nil, fmt.Errorf("find how far tasks have got: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode how far tasks have got: %w", err)
	}
	return out, nil
}

// FindWaitFields reads what these tasks may wait for: their dependencies,
// questions, a hold put on by hand, @prod scenarios with their checks and the
// owner's verdicts on them, and when the status changed to what (Task.BackWaits).
// Of others only the tasks that have one of the first three come back.
func (s *MongoStorage) FindWaitFields(ctx context.Context, reviewed, others []bson.ObjectID) ([]*model.Task, error) {
	some := bson.D{{Key: opExists, Value: true}}
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: slices.Concat(reviewed, others)}}},
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: append([]bson.ObjectID{}, reviewed...)}}}},
			bson.D{{Key: "dependsOn.0", Value: some}},
			bson.D{{Key: "questions.0", Value: some}},
			bson.D{{Key: "heldBy.kind", Value: some}},
		}},
	})
	fields := []string{
		"status", heldFromField, "dependsOn", "heldBy", "heldPassed", "statusHistory.to", "statusHistory.changedAt", "statusHistory.conflictBack",
		"questions.id", "questions.answeredAt", "questions.answeredWith", "questions.ref", "questions.triage", "questions.positions.commentID", "questions.mergePR", "questions.askedAt",
		"scenarios.id", "scenarios.tag", "scenarios.text", "scenarios.updatedAt",
		"prodChecks.scenarioID", "prodChecks.url", "prodChecks.at", "prodChecks.pass",
		"verdicts.id", "verdicts.verdict",
	}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(project(fields, 1)).SetBatchSize(waitBatch))
	if err != nil {
		return nil, fmt.Errorf("find what reviewed tasks wait for: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode what reviewed tasks wait for: %w", err)
	}
	return out, nil
}
