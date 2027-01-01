package storage

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

const (
	fieldPointPath     = "review.points.path"
	pointPathIndexName = "review_points_by_path"
)

// pointPathIndex finds the verdicts that name a file. The task is in the key, so those of
// other projects are passed over without reading them.
func pointPathIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldPointPath, Value: 1}, {Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}, {Key: "taskID", Value: 1}},
		Options: options.Index().SetName(pointPathIndexName).
			SetPartialFilterExpression(bson.D{{Key: fieldPointPath, Value: bson.D{{Key: opExists, Value: true}}}}),
	}
}

// FindPastPoints reads the findings on the files, the newest first. A verdict that decides
// nothing (late, of a foreign commit, brought by a merge) is left out, and so is one of
// another repo and a finding that only repeats one of an earlier round. Each verdict that
// matches has a finding to list, so what is left out takes no place of the limit.
func (s *CommentMongoStorage) FindPastPoints(ctx context.Context, q *task.PastQuery) ([]task.PastPoint, error) {
	if q.Repo == "" || len(q.Files) == 0 || q.Limit <= 0 {
		return nil, nil
	}
	tasks, err := s.verdictTasks(ctx, q.ProjectID)
	if err != nil {
		return nil, err
	}
	delete(tasks, q.NotTask)
	if len(tasks) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldPointPath, Value: bson.D{{Key: "$in", Value: q.Files}}}, // $elemMatch alone would sort in memory
		{Key: "review.points", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "path", Value: bson.D{{Key: "$in", Value: q.Files}}}, {Key: "unfixed", Value: bson.D{{Key: "$ne", Value: true}}}}}}},
		{Key: "review.repo", Value: strings.ToLower(q.Repo)},
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: slices.Collect(maps.Keys(tasks))}}},
		{Key: "review.late", Value: bson.D{{Key: "$ne", Value: true}}},
		{Key: "review.foreign", Value: bson.D{{Key: "$ne", Value: true}}},
		{Key: "deletedAt", Value: nil},
		{Key: "mergedFrom", Value: nil},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetHint(pointPathIndexName).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(q.Limit)).
		SetProjection(bson.D{{Key: "taskID", Value: 1}, {Key: fieldCreatedAt, Value: 1}, {Key: "review.sha", Value: 1}, {Key: "review.points", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find past findings: %w", err)
	}
	var rows []*model.Comment
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode past findings: %w", err)
	}
	var out []task.PastPoint
	for _, c := range rows {
		for _, p := range c.Review.Points {
			if p.Unfixed || !slices.Contains(q.Files, p.Path) {
				continue
			}
			if out = append(out, task.PastPoint{TaskKey: tasks[c.TaskID].Key, SHA: c.Review.SHA, At: c.CreatedAt, Point: p}); len(out) == q.Limit {
				return out, nil
			}
		}
	}
	return out, nil
}
