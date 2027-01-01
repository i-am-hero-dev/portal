package storage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// Verdicts returns the review verdicts written on these tasks: task, time,
// verdict, commit, author and whether the reviewer is known only. A comment that a
// merge brought from another task is left out: it is about that task's work. So is one at
// a commit that is not work of the task.
func (s *CommentMongoStorage) Verdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error) {
	return s.verdicts(ctx, taskIDs, bson.E{Key: "review.foreign", Value: bson.D{{Key: "$ne", Value: true}}})
}

// CommitVerdicts returns the verdicts written on these tasks that are about a commit of
// the main branch alone (Review.About). They say nothing about the task.
func (s *CommentMongoStorage) CommitVerdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error) {
	return s.verdicts(ctx, taskIDs, bson.E{Key: "review.about", Value: bson.D{{Key: "$gt", Value: ""}}})
}

func (s *CommentMongoStorage) verdicts(ctx context.Context, taskIDs []bson.ObjectID, which bson.E) ([]*model.Comment, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}},
		{Key: "deletedAt", Value: nil},
		{Key: "mergedFrom", Value: nil},
		{Key: "review.verdict", Value: bson.D{{Key: opExists, Value: true}}},
		which,
	})
	fields := bson.D{{Key: "taskID", Value: 1}, {Key: "authorID", Value: 1}, {Key: "authorType", Value: 1}, {Key: fieldCreatedAt, Value: 1}, {Key: "review.verdict", Value: 1}, {Key: "review.sha", Value: 1}, {Key: "review.reviewerUnknown", Value: 1}, {Key: "review.late", Value: 1}, {Key: "review.takesBack", Value: 1}, {Key: "review.noSecondOpinion", Value: 1}, {Key: "review.about", Value: 1}, {Key: "review.decidedAt", Value: 1}, {Key: "review.report", Value: 1}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(fields).SetBatchSize(taskBatch))
	if err != nil {
		return nil, fmt.Errorf("find verdicts: %w", err)
	}
	var out []*model.Comment
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode verdicts: %w", err)
	}
	model.ByDecision(out)
	return out, nil
}

// ReviewedAt returns the tasks with a verdict since then that names one of these
// commits, by 7 of its digits or more. shas are full.
func (s *CommentMongoStorage) ReviewedAt(ctx context.Context, shas []string, since time.Time) ([]bson.ObjectID, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldVerdict, Value: bson.D{{Key: opExists, Value: true}}},
		{Key: fieldCreatedAt, Value: bson.D{{Key: "$gte", Value: since}}},
		{Key: "deletedAt", Value: nil},
		{Key: "mergedFrom", Value: nil},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetHint(verdictIndexName).SetBatchSize(taskBatch).
		SetProjection(bson.D{{Key: "taskID", Value: 1}, {Key: "review.sha", Value: 1}, {Key: "review.about", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the reviews of commits: %w", err)
	}
	var rows []model.Comment
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode the reviews of commits: %w", err)
	}
	var out []bson.ObjectID
	for i := range rows {
		named := cmp.Or(rows[i].Review.SHA, rows[i].Review.About)
		if len(named) >= 7 && !slices.Contains(out, rows[i].TaskID) &&
			slices.ContainsFunc(shas, func(sha string) bool { return strings.HasPrefix(sha, named) }) {
			out = append(out, rows[i].TaskID)
		}
	}
	return out, nil
}

// LastHandOver returns the newest report that handed the task over for review
// and named commits, else the newest one that named none; nil when there is no
// such report. A later report without commits, such as an answer to a scenario,
// does not hide the commits before it. Only the time and the commits are read.
// Reports that a merge brought from another task are left out, as in Verdicts.
func (s *CommentMongoStorage) LastHandOver(ctx context.Context, taskID bson.ObjectID) (*model.Comment, error) {
	filter := handOvers(ctx, taskID)
	named := append(slices.Clone(filter), bson.E{Key: "report.commits.0", Value: bson.D{{Key: opExists, Value: true}}})
	opts := options.FindOne().SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).
		SetProjection(bson.D{{Key: "taskID", Value: 1}, {Key: fieldCreatedAt, Value: 1}, {Key: "report.commits", Value: 1}})
	for _, f := range []bson.D{named, filter} {
		var c model.Comment
		err := s.coll.FindOne(ctx, f, opts).Decode(&c)
		if err == nil {
			return &c, nil
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, fmt.Errorf("find the last hand-over: %w", err)
		}
	}
	return nil, nil //nolint:nilnil // no hand-over is an answer, not a failure
}

// Reported returns the commits that the reports of the task name, whatever their state.
func (s *CommentMongoStorage) Reported(ctx context.Context, taskID bson.ObjectID) ([]string, error) {
	all, err := s.FindByTaskID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return model.ReportedCommits(all), nil
}

// HandOvers returns every report that handed the task over, with its time, author
// and commits only. Reports that a merge brought from another task are left out.
func (s *CommentMongoStorage) HandOvers(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error) {
	cur, err := s.coll.Find(ctx, handOvers(ctx, taskID), options.Find().
		SetProjection(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "authorID", Value: 1}, {Key: "authorName", Value: 1}, {Key: "authorType", Value: 1}, {Key: "report.commits", Value: 1}, {Key: "report.state", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the hand-overs: %w", err)
	}
	var out []*model.Comment
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the hand-overs: %w", err)
	}
	return out, nil
}

// HandedOver returns every report that handed one of the tasks over, with its task,
// time, state and commits only, the oldest first. Reports that a merge brought from another task are left out.
func (s *CommentMongoStorage) HandedOver(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	cur, err := s.coll.Find(ctx, handOvers(ctx, bson.D{{Key: "$in", Value: taskIDs}}), options.Find().SetBatchSize(taskBatch).
		SetProjection(bson.D{{Key: "taskID", Value: 1}, {Key: fieldCreatedAt, Value: 1}, {Key: "report.commits", Value: 1}, {Key: "report.state", Value: 1}}).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the hand-overs of tasks: %w", err)
	}
	var out []*model.Comment
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the hand-overs of tasks: %w", err)
	}
	return out, nil
}

// handOvers is the filter; task is one id or a condition on it.
func handOvers(ctx context.Context, task any) bson.D {
	return mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: task},
		{Key: "deletedAt", Value: nil},
		{Key: "mergedFrom", Value: nil},
		{Key: "type", Value: model.CommentReport},
		{Key: "report.state", Value: model.ReportReadyForReview},
	})
}

// DeletedWork returns the deleted reports and reviews of the task, the oldest first.
func (s *CommentMongoStorage) DeletedWork(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: taskID},
		{Key: "deletedAt", Value: bson.D{{Key: "$ne", Value: nil}}},
		{Key: "type", Value: inCommentTypes(model.CommentReview, model.CommentReport)},
	}))
	if err != nil {
		return nil, fmt.Errorf("find deleted reports and reviews: %w", err)
	}
	var out []*model.Comment
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deleted reports and reviews: %w", err)
	}
	model.SortComments(out)
	return out, nil
}
