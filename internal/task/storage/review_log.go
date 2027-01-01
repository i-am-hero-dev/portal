package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

const (
	// taskBatch lets a whole project come in one answer.
	taskBatch    = 10000
	fieldVerdict = "review.verdict"
	// verdictIndexName: a database that once got the index without the task has it
	// as review_verdicts; under that name this one could not be made.
	verdictIndexName = "review_verdicts_by_task"
)

// verdictIndex holds the review verdicts only, a small part of the comments, in
// time order: "what was reviewed since" reads no other comment. The task is in
// the key, so verdicts of other projects are passed over without reading them.
func verdictIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}, {Key: "taskID", Value: 1}},
		Options: options.Index().SetName(verdictIndexName).
			SetPartialFilterExpression(bson.D{{Key: fieldVerdict, Value: bson.D{{Key: opExists, Value: true}}}}),
	}
}

// FindProjectVerdicts reads the newest verdicts of a project. A comment does not
// name its project, so the project's tasks are read first and the verdicts are
// picked by them; a task that moved to another project takes its verdicts along.
func (s *CommentMongoStorage) FindProjectVerdicts(ctx context.Context, q *task.VerdictQuery) ([]*task.ProjectVerdict, error) {
	tasks, err := s.verdictTasks(ctx, q.ProjectID)
	if err != nil || len(tasks) == 0 {
		return nil, err
	}
	ids := make(bson.A, 0, len(tasks))
	for id := range tasks {
		ids = append(ids, id)
	}
	when := bson.D{{Key: "$gte", Value: q.Since}}
	if !q.Before.IsZero() {
		when = append(when, bson.E{Key: "$lte", Value: q.Before})
	}
	filter := bson.D{
		{Key: fieldVerdict, Value: bson.D{{Key: opExists, Value: true}}},
		{Key: fieldCreatedAt, Value: when},
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: "deletedAt", Value: nil},
		{Key: "mergedFrom", Value: nil},
	}
	if !q.Before.IsZero() { // two verdicts may have the same time
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldCreatedAt, Value: bson.D{{Key: "$lt", Value: q.Before}}}},
			bson.D{{Key: "_id", Value: bson.D{{Key: "$lt", Value: q.BeforeID}}}},
		}})
	}
	// The hint: by the task ids the planner may choose the index of a task's
	// comments and read every comment of the project.
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, filter), options.Find().SetHint(verdictIndexName).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).
		SetProjection(bson.D{{Key: "body", Value: 0}}).SetLimit(int64(q.Limit)).SetBatchSize(waitBatch))
	if err != nil {
		return nil, fmt.Errorf("find project verdicts: %w", err)
	}
	var out []*task.ProjectVerdict
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode project verdicts: %w", err)
	}
	for _, v := range out {
		v.Task = tasks[v.TaskID]
	}
	return out, nil
}

// verdictTasks are the tasks of a project by id, with what a verdict shows.
func (s *CommentMongoStorage) verdictTasks(ctx context.Context, projectID bson.ObjectID) (map[bson.ObjectID]task.VerdictTask, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "deletedAt", Value: nil}})
	cur, err := s.coll.Database().Collection("tasks").Find(ctx, filter, options.Find().SetBatchSize(taskBatch).
		SetProjection(bson.D{{Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "status", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find tasks of the verdicts: %w", err)
	}
	var rows []struct {
		ID               bson.ObjectID `bson:"_id"`
		task.VerdictTask `bson:",inline"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode tasks of the verdicts: %w", err)
	}
	out := make(map[bson.ObjectID]task.VerdictTask, len(rows))
	for i := range rows {
		out[rows[i].ID] = rows[i].VerdictTask
	}
	return out, nil
}

// FindReviewHistory reads the structured verdicts and reports of a task, the
// newest first, without the bodies: they repeat the structured part as text.
func (s *CommentMongoStorage) FindReviewHistory(ctx context.Context, taskID bson.ObjectID, limit int) ([]*model.Comment, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldVerdict, Value: bson.D{{Key: opExists, Value: true}}}},
			bson.D{{Key: "report.state", Value: bson.D{{Key: opExists, Value: true}}}},
		}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetLimit(int64(limit)).SetBatchSize(waitBatch).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).
		SetProjection(bson.D{{Key: "body", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("find review history: %w", err)
	}
	var out []*model.Comment
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode review history: %w", err)
	}
	return out, nil
}
