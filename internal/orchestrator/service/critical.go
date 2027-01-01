package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// CriticalStep is a step of a critical task of the project that has nobody, nil without one.
// Unlike the hand-out it is not narrowed by the setting of what goes out by itself: a run
// hands out any task.
func (s *Service) CriticalStep(ctx context.Context, projectID bson.ObjectID) (*orchestrator.CriticalStep, error) {
	if s.cfg.MayStart == nil { // said aloud: else the rule would be off without a sign
		return nil, errors.New("orchestrator: no rule says what may start")
	}
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	settle := map[string]bool{}
	step, err := s.cfg.Events.CriticalOpen(actor.WithOwner(ctx, set.OwnerID), projectID, s.now(), func(ctx context.Context, t *taskmodel.Task) error {
		only, err := s.cfg.MayStart(ctx, t)
		settle[t.Key] = only
		return err
	})
	// Also for a back: a run's assign_task gives only the step to settle a text that was sent back.
	if err == nil && step != nil && settle[step.TaskKey] {
		step.Step = orchestrator.CriticalSettle
	}
	return step, err
}
