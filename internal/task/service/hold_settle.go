package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ProjectDeleted is the event after a project and its tasks are deleted.
const ProjectDeleted = "project.deleted"

// SetHoldTimer registers what settles a task again when its hold ends by date.
func (s *TaskService) SetHoldTimer(t task.HoldTimer) { s.holdTimer = t }

type holdEnded func(ctx context.Context, id bson.ObjectID) error

// SetHoldEnded sets who is told of a task that is back in review from hold: what it waited
// for may have been the last thing that kept it open. Call it before the first change.
func (s *TaskService) SetHoldEnded(f holdEnded) {
	s.holdEnded = f
}

// SettleHold moves the task to hold when something it waits for stands, and
// back to its workflow status when nothing does. The reasons are the same for
// every reader of the task, so they are read without the caller's areas.
func (s *TaskService) SettleHold(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
	ctx = areascope.With(ctx, nil)
	if s.holds == nil {
		return s.storage.FindByID(ctx, id)
	}
	var ends *time.Time
	var returned bool
	t, moved, err := task.EditStored(ctx, s.storage, id, func(t *model.Task) (bool, error) {
		if t.Status == model.StatusHold && t.HeldFrom == "" {
			// Not put on hold by us, so nobody knows where it goes back to.
			logctx.L(ctx, s.log).Warn("a task on hold has no status to go back to, left as it is", zap.String("key", t.Key))
			return false, nil
		}
		returned = false // by this try
		held, err := s.holds.Holds(ctx, []*model.Task{t})
		if err != nil {
			return false, fmt.Errorf("read what the task waits for: %w", err)
		}
		ends = nextEnd(held[t.ID])
		waits := held[t.ID] != nil && len(held[t.ID].Reasons) > 0 && t.CanBeHeld()
		if waits == (t.Status == model.StatusHold) {
			return false, nil
		}
		now := utc.Now()
		change := model.HeldChange{At: now, By: "system", Ended: !waits}
		if waits {
			t.PutOnHold()
			change.Text = loggedReason(t, &held[t.ID].Reasons[0])
		} else {
			t.EndHold()
			if returned, err = s.returnUnheld(ctx, t, now); err != nil {
				return false, err
			}
			if returned {
				change.Text = unheldLine
			}
		}
		t.LastStatusChangeAt = &now
		t.LogHold(change)
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("settle the hold of a task: %w", err)
	}
	s.startHoldTimer(ctx, t, ends)
	if moved {
		s.publishEvent(answerby.PastRequest(ctx), "task.updated", tenant.MustGet(ctx), t, "head", "activity", "review", "history")
	}
	if moved && returned {
		s.auditStatusChange(answerby.PastRequest(ctx), t, model.StatusInProgress, tenant.MustGet(ctx), true)
		notify(answerby.PastRequest(ctx), s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeStatus, From: model.StatusInProgress, To: t.Status, Task: t})
	}
	if moved && t.Status == model.StatusReview && s.holdEnded != nil {
		if err = s.holdEnded(answerby.PastRequest(ctx), t.ID); err != nil {
			logctx.L(ctx, s.log).Warn("nobody looks whether the task can be closed after its hold, the daily look does", zap.String("key", t.Key), zap.Error(err))
		}
	}
	return t, nil
}

// settled is SettleHold after a write of t that is stored already: a failure is
// logged, and the event of that write makes the hub settle the task again.
func (s *TaskService) settled(ctx context.Context, t *model.Task) *model.Task {
	if s.holds != nil {
		fresh, err := s.SettleHold(ctx, t.ID)
		if err == nil {
			return fresh
		}
		logctx.L(ctx, s.log).Warn("hold not settled", zap.String("key", t.Key), zap.Error(err))
	}
	same := *t
	return &same
}

// nextEnd is when the first reason that has a date ends, nil without one.
func nextEnd(h *task.Held) *time.Time {
	var first *time.Time
	if h != nil {
		for i := range h.Reasons {
			if u := h.Reasons[i].Until; u != nil && (first == nil || u.Before(*first)) {
				first = u
			}
		}
	}
	return first
}

// startHoldTimer may run for the same date many times: there is one timer.
func (s *TaskService) startHoldTimer(ctx context.Context, t *model.Task, ends *time.Time) {
	if s.holdTimer == nil || ends == nil {
		return
	}
	if err := s.holdTimer.HoldEnds(ctx, t.TenantID, t.ID, *ends); err != nil {
		logctx.L(ctx, s.log).Warn("hold timer not started, the next start of the hub does it", zap.String("key", t.Key), zap.Error(err))
	}
}

// OnHoldEvent settles the task an event is about and the tasks that wait for
// it. It runs for every event that can start or end a hold: a question, a
// verdict, a report, a check, a deploy, a closed or deleted task, a date. After a
// deleted project it settles all tasks on hold: any may wait for a task of it.
func (s *TaskService) OnHoldEvent(ctx context.Context, evt *eventmodel.Event) error {
	var p struct {
		ID     string `json:"id"`
		TaskID string `json:"taskID"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil {
		return fmt.Errorf("read the task of an event: %w", err)
	}
	if p.TaskID == "" {
		p.TaskID = p.ID
	}
	id, notTask := bson.ObjectIDFromHex(p.TaskID)
	if notTask != nil || evt.TenantID == "" {
		return nil //nolint:nilerr // an event about no task settles nothing
	}
	ctx = areascope.With(tenant.Set(ctx, evt.TenantID), nil)
	st, ok := s.storage.(task.HoldReader)
	if !ok {
		return errors.New("this storage cannot find waiting tasks")
	}
	ids := []bson.ObjectID{id}
	return persist(ctx, func(ctx context.Context) error {
		if evt.EventType == ProjectDeleted {
			held, err := st.FindAllHeld(ctx)
			return errors.Join(err, s.settleAll(ctx, held))
		}
		waiting, err := st.FindWaitingFor(ctx, id)
		if err != nil {
			return err
		}
		return s.settleAll(ctx, append(ids, waiting...))
	})
}

func (s *TaskService) settleAll(ctx context.Context, ids []bson.ObjectID) error {
	var failed error
	for _, id := range ids {
		if _, err := s.SettleHold(ctx, id); err != nil && !errors.Is(err, task.ErrTaskNotFound) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// SettleHolds settles every task that is on hold or may be, at each start of the
// hub: for what happened while it was down, and for the tasks that waited before
// hold was a stored status.
//
// A hub from before that does not know the status hold. After a rollback to one,
// give the tasks their workflow status back; the next newer hub holds them again:
//
//	db.tasks.updateMany({status: "hold", heldFrom: {$gt: ""}}, [{$set: {status: "$heldFrom"}}, {$unset: "heldFrom"}])
//
// One that does not know the kind decision keeps such a hold until somebody lifts it.
func (s *TaskService) SettleHolds(ctx context.Context) error {
	st, ok := s.storage.(task.HoldReader)
	if !ok {
		return errors.New("this storage cannot list tasks on hold")
	}
	list, err := st.FindMayBeHeldAnywhere(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, t := range list {
		failed = errors.Join(failed, s.settleAll(tenant.Set(ctx, t.TenantID), []bson.ObjectID{t.ID}))
	}
	logctx.L(ctx, s.log).Info("holds settled", zap.Int("tasks", len(list)), zap.Error(failed))
	return failed
}
