package service

import (
	"context"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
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
	return s.createComment(ctx, taskID, r.Markdown(), model.CommentReview, nil, r)
}
