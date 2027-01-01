package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// SetCloseHold installs the reviews a task must pass before an agent closes it.
func (s *TaskService) SetCloseHold(h task.CloseHold) { s.closeHold = h }

var _ task.HandOvers = (*TaskService)(nil)

// HandedOver passes the report on to the review hook, when that one wants it.
func (s *TaskService) HandedOver(ctx context.Context, taskID bson.ObjectID) error {
	if h, ok := s.reviewHook.(task.HandOvers); ok {
		return h.HandedOver(ctx, taskID)
	}
	return nil
}

// closeHoldHelp says what ends a hold, and names no person: an agent that read
// "or a person closes it" asked the owner to do it.
const closeHoldHelp = ". An agent does not pass this hold: wait for a review that still runs. A check or codex review that got no reviewer " +
	"is answered by a new ok of another review on the commit it names (start_review with that commit; one that the tier asks of Codex, by " +
	"Codex only). After a back, for a security review, and when that commit has a verdict already, a new commit has to take its place: push " +
	"it to the same pull request while that is open, else to the same branch of the same repo, and hand it over; it needs an ok of its own, of Codex where the tier asks for it. Do not ask the owner to set the status"

// checkCloseHold refuses everybody but a person while a review holds the task.
func (s *TaskService) checkCloseHold(ctx context.Context, t *model.Task) error {
	if s.closeHold == nil || byPerson(ctx) {
		return nil
	}
	why, err := s.closeHold.HoldsClose(ctx, t)
	if err != nil {
		return fmt.Errorf("check the reviews before closing: %w", err)
	}
	if why != "" {
		return errx.Forbidden(why + closeHoldHelp)
	}
	return nil
}

// auditPassedHold notes that a person closed the task over a review that held
// it. It runs after the close was stored, like the entry of the status change.
func (s *TaskService) auditPassedHold(ctx context.Context, t *model.Task, tenantID string) {
	if s.closeHold == nil || t.Status != model.StatusDone || !byPerson(ctx) {
		return
	}
	why, err := s.closeHold.HoldsClose(ctx, t)
	if err != nil {
		logctx.L(ctx, s.log).Warn("reviews of a closed task not read", zap.String("key", t.Key), zap.Error(err))
		return
	}
	if why == "" {
		return
	}
	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: "held: " + why, To: "closed by a person",
		ObjectResource: "task_review_hold", ObjectAction: auditmodel.ActionUpdate,
		UserID: actor.OwnerOr(ctx, tenantID), ObjectID: t.ID.Hex(),
	})
}

func byPerson(ctx context.Context) bool {
	return actor.FromContext(ctx, tenant.Get(ctx)).Type == actor.TypeUser
}
