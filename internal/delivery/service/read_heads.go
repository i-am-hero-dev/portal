package service

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// readHeads has the last commits of the task's own pull requests in repo read
// from GitHub. A zero taskID: it has none. A failure is logged only, GitHub must not
// send the event again for it.
func (s *Service) readHeads(t *target, key string, taskID bson.ObjectID, repo string) {
	if s.liveHeads == nil || taskID.IsZero() {
		return
	}
	if err := s.liveHeads.Read(t.ctx, taskID, repo); err != nil {
		logctx.L(t.ctx, s.cfg.Logger).Warn("delivery: the last commit of a pull request is not read from GitHub", zap.String("task", key), zap.Error(err))
	}
}
