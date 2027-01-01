package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// endedClaims is the storage's side of ReleaseEnded.
type endedClaims interface {
	ClaimsOfEnded(ctx context.Context, e *model.EndedHolder, now time.Time) ([]*model.Task, error)
	ClearClaimOfEnded(ctx context.Context, taskID bson.ObjectID, c *model.Claim, e *model.EndedHolder, now time.Time) error
}

// ReleaseEnded frees the tasks an agent session held when it ended, as if it had
// released them: the status stays. A claim that changed meanwhile is left alone.
// One that fails does not keep the others; after an error calling again goes on.
func (s *TaskService) ReleaseEnded(ctx context.Context, e *model.EndedHolder) error {
	st, ok := s.storage.(endedClaims)
	if !ok {
		return errors.New("task storage cannot find the claims of a session")
	}
	tenantID, now := tenant.MustGet(ctx), utc.Now()
	held, err := st.ClaimsOfEnded(ctx, e, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range held {
		err = st.ClearClaimOfEnded(ctx, t.ID, t.Claim, e, now)
		if errors.Is(err, task.ErrClaimNotHeld) || errors.Is(err, task.ErrTaskNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("release task %s: %w", t.ID.Hex(), err))
			continue
		}
		// The holder gave it back itself: nobody has to be told to stop.
		who := actor.Actor{ID: t.Claim.ActorID, Type: model.ClaimActorType(t.Claim.ActorType), Name: t.Claim.ActorName}
		s.afterRelease(actor.Set(ctx, who), t.ID, tenantID, t, who, now)
		logctx.L(ctx, s.log).Info("claim released: its session ended", zap.String("task_id", t.ID.Hex()), zap.String("session", e.SessionID))
	}
	return errors.Join(errs...)
}
