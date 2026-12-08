package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// StartOn queues a run of the task in mode; with pin set only that runner
// may lease it (the owner chose the machine, HERO-160). The caller checks
// that the runner is the tenant's and not revoked.
func (s *Runs) StartOn(ctx context.Context, taskID, mode string, pin *bson.ObjectID) (*model.Run, error) {
	switch mode {
	case model.ModeTest, model.ModeAuto, model.ModeHandsOn:
	default:
		return nil, errx.Validation("unknown run mode " + mode)
	}
	return s.queue(ctx, taskID, mode, func(r *model.Run) { r.PinnedRunnerID = pin })
}
