package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
)

// TaskView is the task facts the runs line needs.
func (s *Runs) TaskView(ctx context.Context, taskID bson.ObjectID) (forAgent bool, prs []string, err error) {
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return false, nil, err
	}
	if s.prs != nil {
		if prs, err = s.prs.PRBranches(ctx, taskID); err != nil {
			s.cfg.Log.Warn("task PRs for the runs line", zap.Error(err))
		}
	}
	return tags.IsAgentTask(t), append(prs, linkedPRs(t)...), nil
}

// ListByTask lists the task's last runs.
func (s *Runs) ListByTask(ctx context.Context, taskID bson.ObjectID) ([]*model.Run, error) {
	return s.cfg.Runs.ListByTask(ctx, taskID, 5)
}
