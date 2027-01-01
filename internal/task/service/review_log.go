package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var _ task.ReviewLog = (*CommentServiceImpl)(nil)

// reviewLogStore is the storage behind ReviewLog; the Mongo storage has it
// (kept off CommentStorage so its mocks stay).
type reviewLogStore interface {
	FindProjectVerdicts(ctx context.Context, q *task.VerdictQuery) ([]*task.ProjectVerdict, error)
	FindReviewHistory(ctx context.Context, taskID bson.ObjectID, limit int) ([]*model.Comment, error)
}

var errNoReviewLog = errors.New("this comment storage cannot read the review log")

// ProjectVerdicts implements task.ReviewLog.
func (s *CommentServiceImpl) ProjectVerdicts(ctx context.Context, q task.VerdictQuery) ([]*task.ProjectVerdict, bool, error) {
	store, ok := s.storage.(reviewLogStore)
	if !ok {
		return nil, false, errNoReviewLog
	}
	limit := q.Limit
	if limit <= 0 {
		limit = task.DefaultVerdicts
	}
	limit = min(limit, task.MaxVerdicts)
	q.Limit = limit + 1 // one more tells whether there are more
	rows, err := store.FindProjectVerdicts(ctx, &q)
	if err != nil {
		return nil, false, err
	}
	return rows[:min(limit, len(rows))], len(rows) > limit, nil
}

// TaskHistory implements task.ReviewLog.
func (s *CommentServiceImpl) TaskHistory(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, bool, error) {
	store, ok := s.storage.(reviewLogStore)
	if !ok {
		return nil, false, errNoReviewLog
	}
	rows, err := store.FindReviewHistory(ctx, taskID, task.MaxHistory+1)
	if err != nil {
		return nil, false, err
	}
	return rows[:min(task.MaxHistory, len(rows))], len(rows) > task.MaxHistory, nil
}
