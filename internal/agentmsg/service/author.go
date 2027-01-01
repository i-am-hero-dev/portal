package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// TellAuthor sends text to the session that worked on the task last. Without one that
// is open and takes messages nothing is sent: the task itself says the same. id is that of the message, so a repeated call
// sends nothing more.
func (s *Service) TellAuthor(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, text string) {
	if s.cfg.Intervals == nil || s.cfg.Sessions == nil {
		return
	}
	ivs, err := s.ownIntervals(ctx, t.ID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("message to the author: task sessions", zap.String("task", t.Key), zap.Error(err))
		return
	}
	if last := lastInterval(ivs); last != nil {
		s.directAs(ctx, t, id, last.SessionID, text, "iamhero", s.now())
	}
}
