package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// StartOn queues a run of the task in mode; with pin set only that runner
// may lease it (the owner chose the machine, HERO-160). The caller checks
// that the runner is the tenant's and not revoked. profile is the Claude
// login this start uses ("" = the runner's default); the caller checked it
// against the pinned runner.
func (s *Runs) StartOn(ctx context.Context, taskID, mode string, pin *bson.ObjectID, profile string, danger model.DangerChoice) (*model.Run, error) {
	switch mode {
	case model.ModeTest, model.ModeAuto, model.ModeHandsOn:
	default:
		return nil, errx.Validation("unknown run mode " + mode)
	}
	if profile != "" && (pin == nil || mode != model.ModeHandsOn) {
		return nil, errx.Validation("a Claude login can be picked only for an Open Claude start on one chosen machine")
	}
	if profile != "" && !model.ProfileNameRe.MatchString(profile) {
		return nil, errx.Validation("that is not a Claude profile name")
	}
	return s.queue(ctx, taskID, mode, func(r *model.Run) { r.PinnedRunnerID, r.Profile, r.DangerChoice = pin, profile, danger })
}
