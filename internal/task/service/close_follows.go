package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// overtaken reports that the task is no longer done by this close: a later move, or deleted.
// A read that keeps failing does not: what follows a close has nobody else to do it.
func (s *TaskService) overtaken(ctx context.Context, closed *model.Task) bool {
	var now *model.Task
	err := persist(ctx, func(ctx context.Context) (err error) {
		now, err = s.storage.FindByID(ctx, closed.ID)
		return err
	})
	if errors.Is(err, task.ErrTaskNotFound) {
		return true
	}
	if err != nil {
		logctx.L(ctx, s.log).Warn("a closed task was not read again", zap.String("key", closed.Key), zap.Error(err))
		return false
	}
	return !sameClose(now, closed)
}

// standing is asked before each thing that follows from a close: the task is read again,
// and once the close is overtaken it stays so. Without the gate nothing takes a close back.
func (s *TaskService) standing(ctx context.Context, closed *model.Task) func() bool {
	over := false
	return func() bool {
		if closed == nil || s.epicGate == nil {
			return true
		}
		over = over || s.overtaken(ctx, closed)
		return !over
	}
}

type ownCloseKey struct{}

// ownClose collects the close that auto-complete stores again inside the Update whose own
// close was taken back.
type ownClose struct {
	id     bson.ObjectID
	closed *model.Task
}

func noteOwnClose(ctx context.Context, t *model.Task) {
	if own, ok := ctx.Value(ownCloseKey{}).(*ownClose); ok && own.id == t.ID {
		closed := *t
		own.closed = &closed
	}
}

// unreadAfter stands in for a task that could not be read: the close this call stored, if it
// did. A lost read must not turn a stored close into a refusal that nothing announces.
func unreadAfter(ctx context.Context, epic *model.Task, readErr error) *model.Task {
	own, ok := ctx.Value(ownCloseKey{}).(*ownClose)
	if ok && own.id == epic.ID && own.closed != nil && !errors.Is(readErr, task.ErrTaskNotFound) {
		return own.closed
	}
	return epic
}

// lookAgain is secondLook for Update. A close that is taken back was stored all the same,
// so it is audited. again is the close this very call made after that, while it stands.
func (s *TaskService) lookAgain(ctx context.Context, t *model.Task, shown []model.QABlocker, oldStatus, tenantID string) (now, again *model.Task, refused, err error) {
	own := &ownClose{id: t.ID}
	ctx = context.WithValue(ctx, ownCloseKey{}, own)
	now, refused, err = s.secondLook(ctx, t, shown, func() { s.auditStatusChange(ctx, t, oldStatus, tenantID, true) })
	if err == nil && own.closed != nil && sameClose(now, own.closed) {
		again = own.closed
	}
	return now, again, refused, err
}

// afterAutoComplete does what follows from the close of a parent. Reopened meanwhile, closed
// anew or deleted: what is left belongs to that move, not to this one.
func (s *TaskService) afterAutoComplete(ctx context.Context, parent *model.Task, oldStatus string) {
	stands := s.standing(ctx, parent)
	if !stands() {
		return
	}
	s.requestHostedStop(ctx, parent.ID)
	if !stands() {
		return
	}
	s.closeMootQuestions(ctx, parent, "the task was closed")
	if !stands() {
		return
	}
	// A repeating parent finished by its subtasks schedules its next
	// occurrence, exactly like one ticked off by hand (HERO-41).
	s.spawnNextOccurrence(ctx, parent, oldStatus)
	if stands() {
		s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), parent, "subtasks")
	}
}
