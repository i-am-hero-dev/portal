package storage

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// fieldReviewCommit is set on a run that reviews a commit of its task. Such a
// run is no work on the task: ListByTask leaves it out.
const fieldReviewCommit = "reviewCommit"

// EndedReviews returns the newest runs that reviewed this commit of the task and
// ended by themselves, the newest first. The commit is part of the query, so
// however many runs the task had for other commits, they push none out of the
// limit. sha and a stored id may each be the short form of the other. One whose agent
// never began, or whose computer was lost, says nothing of the commit and is left out.
func (s *RunStorage) EndedReviews(ctx context.Context, taskID bson.ObjectID, sha string, limit int64) ([]*model.Run, error) {
	short := make(bson.A, 0, len(sha))
	for n := range len(sha) {
		short = append(short, sha[:n+1])
	}
	field := fieldReviewCommit + ".sha"
	return s.ended(ctx, taskID, limit, bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: field, Value: bson.D{{Key: "$in", Value: short}}}},
		bson.D{{Key: field, Value: bson.D{{Key: "$regex", Value: "^" + regexp.QuoteMeta(sha)}}}},
	}})
}

// ReportRuns is EndedReviews for the reviews of one hand-over without a commit.
func (s *RunStorage) ReportRuns(ctx context.Context, taskID, report bson.ObjectID, limit int64) ([]*model.Run, error) {
	return s.ended(ctx, taskID, limit, bson.E{Key: fieldReviewCommit + ".report", Value: report})
}

// ended are the newest reviews of the task that match which and ended by themselves.
func (s *RunStorage) ended(ctx context.Context, taskID bson.ObjectID, limit int64, which bson.E) ([]*model.Run, error) {
	return s.newestReviews(ctx, limit, bson.D{
		{Key: "taskID", Value: taskID},
		which,
		{Key: fieldReviewCommit + ".decision", Value: nil},
		{Key: fieldReviewCommit + ".reading", Value: nil},
		{Key: fieldState, Value: bson.D{{Key: "$nin", Value: append(slices.Clone(model.LiveStates), model.RunCancelled)}}},
		{Key: fieldCancelRequested, Value: bson.D{{Key: "$ne", Value: true}}},
		{Key: fieldKeeperIssue, Value: bson.D{{Key: "$ne", Value: model.KeeperExpired}}},
		// One that ended at a usage limit (model.Run.EndedAtLimit) did not review.
		{Key: "$nor", Value: bson.A{bson.D{{Key: fieldLimitUntil, Value: bson.D{{Key: opExists, Value: true}}}, {Key: model.LimitEndedAtField, Value: nil}}, neverBegan()}},
	})
}

// neverBegan matches a hosted run that ended before its agent began, for a reason that can be
// gone the next time: nobody took it, its machine was lost, or the start took too long. The
// first two are ended by the hub, so they have no exit code. Its state does not say it, a
// hosted session is "running" before its agent is attached; its events are stored only after
// the first message was sent. A start that failed for another reason, as a commit that is in no
// repo or a login that is gone, fails again the next time and counts.
func neverBegan() bson.D {
	return bson.D{
		{Key: fieldHigh, Value: bson.D{{Key: "$in", Value: bson.A{nil, 0}}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "exitCode", Value: nil}},
			bson.D{{Key: "reason", Value: bson.D{{Key: "$regex", Value: regexp.QuoteMeta(context.DeadlineExceeded.Error())}}}},
		}},
	}
}

// DecisionRuns returns the newest runs that were to answer this decision comment
// of the task, the newest first. Other reviews of the task do not count.
func (s *RunStorage) DecisionRuns(ctx context.Context, taskID, commentID bson.ObjectID, limit int64) ([]*model.Run, error) {
	return s.newestReviews(ctx, limit, bson.D{{Key: "taskID", Value: taskID}, {Key: fieldReviewCommit + ".decision", Value: commentID}})
}

// ReadingRuns returns the newest runs that were to read this text of the task, the
// newest first.
func (s *RunStorage) ReadingRuns(ctx context.Context, taskID bson.ObjectID, hash string, limit int64) ([]*model.Run, error) {
	return s.newestReviews(ctx, limit, bson.D{{Key: "taskID", Value: taskID}, {Key: fieldReviewCommit + ".readHash", Value: hash}})
}

func (s *RunStorage) newestReviews(ctx context.Context, limit int64, filter bson.D) ([]*model.Run, error) {
	cur, err := s.coll.Find(ctx, mg.WithTenant(ctx, filter),
		options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("find commit reviews: %w", err)
	}
	var out []*model.Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode commit reviews: %w", err)
	}
	return out, nil
}

// commitFilter keeps the review of a commit from a runner that cannot do it: an
// older one would review the default branch in its place, or leave out the brief.
func commitFilter(pipelines []string) bson.D {
	if !slices.Contains(pipelines, model.CodexCommits) {
		return bson.D{{Key: fieldReviewCommit, Value: nil}}
	}
	var f bson.D
	if !slices.Contains(pipelines, model.CodexBriefs) {
		f = append(f, bson.E{Key: fieldReviewCommit + ".brief", Value: nil})
	}
	if !slices.Contains(pipelines, model.CodexDecisions) {
		f = append(f, bson.E{Key: fieldReviewCommit + ".decision", Value: nil})
	}
	if !slices.Contains(pipelines, model.CodexReadings) {
		f = append(f, bson.E{Key: fieldReviewCommit + ".reading", Value: nil})
	}
	if !slices.Contains(pipelines, model.ReportReviews) && !slices.Contains(pipelines, model.ClaudeReports) {
		f = append(f, bson.E{Key: fieldReviewCommit + ".report", Value: nil})
	}
	return f
}
