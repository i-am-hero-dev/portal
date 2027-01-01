package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// runActorClaims is the storage's release by actor ids.
type runActorClaims interface {
	ClearClaimsOfActors(ctx context.Context, actorIDs []string) ([]bson.ObjectID, error)
}

// ReleaseClaimsOf drops the claims the run's tokens (actorIDs) hold, on
// the task and its subtasks, and logs each as released by the runner
// (HERO-288 review: by token id, never a newer run's claim of the same
// task, and subtasks too).
func (s *TaskService) ReleaseClaimsOf(ctx context.Context, actorIDs []string, holder string) error {
	st, ok := s.storage.(runActorClaims)
	if !ok {
		return nil
	}
	freed, err := st.ClearClaimsOfActors(ctx, actorIDs)
	who := actor.Actor{ID: "runner", Type: actor.TypeSystem, Name: "runner"}
	for _, id := range freed {
		s.logClaimEvent(ctx, id, model.ClaimEvent{Action: model.ClaimActionReleased, Holder: holder}, who, utc.Now())
	}
	if len(freed) > 0 {
		logctx.L(ctx, s.log).Info("run claims released", zap.Int("tasks", len(freed)), zap.String("holder", holder), zap.String("tenant", tenant.MustGet(ctx)))
	}
	return err
}
