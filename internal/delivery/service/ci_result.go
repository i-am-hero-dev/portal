package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// readResult has the result of the pull request read whose head the run is of. The event
// only starts the read: which check the repo names and which of its runs counts is asked
// from GitHub. A run that neither passed nor failed is no result. The record says first
// that a read is due: when it cannot be started now, prci.Sweep starts it later.
func (s *Service) readResult(ctx context.Context, d *model.Delivery, run *delivery.CheckRun) {
	if s.ciResults == nil || !s.appAllowed(run.AppID) || run.Conclusion != "success" && run.Conclusion != "failure" || len(d.HeadPRs(run.Repo, run.SHA)) == 0 {
		return
	}
	due := model.CIDue{ID: bson.NewObjectID(), At: utc.Now()}
	if _, _, err := delivery.Change(ctx, s.cfg.Storage, d, func(d *model.Delivery) bool { return d.AskResult(run.Repo, run.SHA, due) }); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: result of the check not marked as due", zap.String("task", d.TaskKey), zap.String("check", run.Name), zap.Error(err))
	}
	if err := s.ciResults.Read(ctx, d.TaskID, run.Repo, run.SHA); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: result of the check not read", zap.String("task", d.TaskKey), zap.String("check", run.Name), zap.Error(err))
	}
}
