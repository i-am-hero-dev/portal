package mcpserver

import (
	"context"
	"strings"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
)

// noVerdictOn reports that no verdict names the commit and none refuses a review of it.
func (s *Server) noVerdictOn(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput) (bool, error) {
	sha := strings.ToLower(strings.TrimSpace(in.SHA))
	if !gitsha.Full(sha) {
		return false, nil // the checks of a brief and of StartReview say what is wrong
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return false, err
	}
	if len(taskmodel.ReviewsOn(comments, t, sha)) > 0 {
		return false, nil
	}
	plain := *in
	plain.Again = ""
	last, err := s.cfg.Handoffs.RefusingVerdict(ctx, t.ID.Hex(), &plain)
	return err == nil && last == nil, err
}
