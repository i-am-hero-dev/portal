package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// CreateReview validates a review and stores it as a "review" comment
// (HERO-225). The status change of a "back" verdict is the caller's: the
// MCP tool walks the workflow so its rules apply.
func (s *CommentServiceImpl) CreateReview(ctx context.Context, taskID string, r *model.Review) (*model.Comment, error) {
	if r == nil {
		return nil, errx.Validation("review is required")
	}
	if err := r.Normalize(); err != nil {
		return nil, errx.Validation(err.Error())
	}
	if r.Repo == "" { // an automatic review knows it
		r.Repo = s.repoReviewed(ctx, taskID, r.AskedSHA)
	}
	return s.createCommentAs(ctx, model.FilingID(ctx), taskID, r.CommentMarkdown(), model.CommentReview, nil, r)
}

// repoReviewed is the repo of the commit sha of the task, "" when nobody knows it. Without
// it later reviews do not get the findings, which is no reason to refuse the verdict.
func (s *CommentServiceImpl) repoReviewed(ctx context.Context, taskID, sha string) string {
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil || sha == "" {
		return ""
	}
	var repos map[string]string
	if known, ok := s.commits.(task.CommitRepos); ok {
		repos, err = known.CommitRepos(ctx, id)
	}
	var said []*model.Comment
	if err == nil {
		said, err = s.storage.FindByTaskID(ctx, id)
	}
	if err != nil {
		logctx.L(ctx, s.log).Warn("a verdict is saved without the repo of its commit", zap.String("taskID", taskID), zap.Error(err))
		return ""
	}
	return model.RepoOfCommit(said, sha, repos)
}

// SetReviewSHA implements task.CommentService.
func (s *CommentServiceImpl) SetReviewSHA(ctx context.Context, commentID bson.ObjectID, sha string) error {
	if err := s.storage.SetReviewSHA(ctx, commentID, sha); err != nil {
		return err
	}
	s.withdrawAnswers(ctx, commentID)
	s.announceNamed(ctx, commentID)
	return nil
}

// ReviewNamed is the event after a stored verdict got its commit: only then it counts,
// also for the limit of backs.
const ReviewNamed = "task.review.named"

func (s *CommentServiceImpl) announceNamed(ctx context.Context, commentID bson.ObjectID) {
	c, err := s.storage.FindByID(ctx, commentID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("a named review is not announced", zap.Error(err), zap.String("commentID", commentID.Hex()))
		return
	}
	s.publishEvent(ctx, ReviewNamed, tenant.MustGet(ctx), commentEvent(c, nil))
}

// SetReviewLate implements task.CommentService.
func (s *CommentServiceImpl) SetReviewLate(ctx context.Context, commentID bson.ObjectID) error {
	return s.markReview(ctx, commentID, func() error { return s.storage.SetReviewLate(ctx, commentID) })
}

// SetReviewFollowUpTask implements task.CommentService.
func (s *CommentServiceImpl) SetReviewFollowUpTask(ctx context.Context, commentID bson.ObjectID, key, body string) error {
	return s.markReview(ctx, commentID, func() error { return s.storage.SetReviewFiled(ctx, commentID, key, body) })
}

// SetReviewTakesBack implements task.CommentService.
func (s *CommentServiceImpl) SetReviewTakesBack(ctx context.Context, commentID bson.ObjectID, sha string) error {
	if err := s.markReview(ctx, commentID, func() error { return s.storage.SetReviewTakesBack(ctx, commentID, sha) }); err != nil {
		return err
	}
	s.withdrawAnswers(ctx, commentID)
	return nil
}

// ReviewMarked is the event after a stored verdict turned out to count for less: the task
// may be on hold already for what it said.
const ReviewMarked = "task.review.marked"

// markReview writes a mark and announces it. The review is read first: an error always
// means that nothing was marked.
func (s *CommentServiceImpl) markReview(ctx context.Context, commentID bson.ObjectID, mark func() error) error {
	c, err := s.storage.FindByID(ctx, commentID)
	if err != nil {
		return fmt.Errorf("read the review to mark: %w", err)
	}
	if err = mark(); err != nil {
		return err
	}
	s.publishEvent(ctx, ReviewMarked, tenant.MustGet(ctx), commentEvent(c, nil))
	return nil
}
