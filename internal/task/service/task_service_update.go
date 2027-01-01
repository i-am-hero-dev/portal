package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Update validates and applies changes to an existing task. When a subtask's status
// changes to/from "done", triggers auto-complete or auto-revert of the parent task.
// The whole task is written, so the write holds only while the task is as it was
// read; otherwise the input is applied to the newer one.
func (s *TaskService) Update(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error) {
	if input.CloseDirect {
		return s.closeDirect(ctx, id, input)
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}

	t, err := s.tryUpdate(ctx, oid, input)
	for i := 1; i < task.WriteTries && input.From == nil && errors.Is(err, task.ErrTaskChanged); i++ {
		t, err = s.tryUpdate(ctx, oid, input)
	}
	return t, err
}

// tryUpdate reads, changes and stores the task once. Nothing is written or
// announced before the store, so it can run again after ErrTaskChanged.
func (s *TaskService) tryUpdate(ctx context.Context, oid bson.ObjectID, input *task.UpdateInput) (*model.Task, error) {
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, fmt.Errorf("find task for update: %w", err)
	}
	if input.From != nil && t.Rev != input.From.Rev {
		return nil, task.ErrTaskChanged
	}
	rev := t.Rev
	t.PendingRev = &rev
	if input.WhileClaimed != nil {
		t.PendingClaim = &model.ClaimGuard{At: utc.Now(), Held: input.WhileClaimed}
	}
	// From here to the store t has its workflow status: that is what an update changes.
	onHold := t.EndHold()

	if err = s.refuseWhileAwaitingReview(ctx, t, input); err != nil {
		return nil, err
	}

	before, oldStatus := *t, t.Status
	oldTitle, oldDescription := t.Title, t.Description
	oldAssignee, oldWake := assigneeOf(t), t.WakeAt()

	if err := s.applyUpdateFields(ctx, t, input); err != nil {
		return nil, err
	}
	t.AddFiledPoints(input.FiledPoints)
	if err := applyGTDFields(t, input); err != nil {
		return nil, err
	}
	if err := applyRepeat(t, input); err != nil {
		return nil, err
	}
	if err := s.applyHold(ctx, t, input, oldStatus); err != nil {
		return nil, err
	}

	// BlockedBy validation — only for subtasks.
	// nil = don't change, empty slice = clear, non-empty = set new blockers.
	if input.BlockedBy != nil {
		if len(input.BlockedBy) == 0 {
			t.BlockedBy = nil
		} else {
			blockedByOIDs, bErr := s.parseAndValidateBlockedBy(ctx, t, input.BlockedBy)
			if bErr != nil {
				return nil, bErr
			}
			t.BlockedBy = blockedByOIDs
		}
	}

	if err := s.applyDependsOn(ctx, t, input, oldStatus); err != nil {
		return nil, err
	}
	move, mErr := s.applyParent(ctx, t, input)
	if mErr != nil {
		return nil, mErr
	}
	if err := s.checkHandOver(ctx, t, input, oldStatus); err != nil {
		return nil, err
	}
	syncCompletedAt(t, oldStatus)
	markEdited(ctx, &before, t)

	tenantID := tenant.MustGet(ctx)

	// Record the status change in the embedded history now; the audit entry
	// waits until the task is stored.
	statusChanged := input.Status != nil && t.Status != oldStatus
	if statusChanged {
		note := ""
		if input.Reason != nil {
			note = *input.Reason
		}
		s.recordStatusChange(ctx, t, oldStatus, tenantID, note, input.Auto || input.RestoresReview)
		last := &t.StatusHistory[len(t.StatusHistory)-1]
		last.SentBackAt, last.MovedFor, last.ConflictBack = input.SentBackAt, input.MovedFor, input.ConflictBack
		if input.SentBackAt != "" && note != "" {
			last.Reason = note // why iamhero sent it back
		}
	}

	if !input.RestoresReview {
		if err := s.markReview(ctx, t, oldStatus); err != nil {
			return nil, err
		}
	}
	if onHold {
		moved, uErr := s.liftLeavesUnheld(ctx, t, input)
		if uErr != nil {
			return nil, uErr
		}
		statusChanged = statusChanged || moved
	}
	stop := (statusChanged && model.IsClosed(t.Status)) || oldAssignee != assigneeOf(t)
	t.PendingHostedStop = stop
	if input.Hold != nil || onHold && input.LiftHold == nil {
		t.PutOnHold()
	}
	if err := task.StoreGuarded(ctx, s.storage, t); err != nil {
		return nil, fmt.Errorf("update task: %w", err)
	}
	ctx = answerby.PastRequest(ctx) // stored: what follows does not stop with the request
	var refused error
	var closed *model.Task // the close that what follows belongs to
	done := false          // auto-complete has stored it again and done its part
	if statusChanged && t.Status == model.StatusDone {
		stored := *t
		var again *model.Task
		if t, again, refused, err = s.lookAgain(ctx, t, shownTo(ctx, input), oldStatus, tenantID); err != nil {
			return nil, err
		}
		switch {
		case again != nil:
			closed, refused, done = again, nil, true
		case refused != nil: // the other changes are stored: announce them, not the close
			// Nothing below may follow from the close, also when a later one is left alone.
			statusChanged, stop, oldStatus = false, oldAssignee != assigneeOf(t), t.Status
		default:
			closed = &stored
		}
	}
	stands := s.standing(ctx, closed)
	shown := s.settled(ctx, t) // the update may have changed what the task waits for
	t.EndHold()
	if stop && (oldAssignee != assigneeOf(t) || !done && stands()) {
		s.requestHostedStop(ctx, t.ID)
	}
	s.auditStatusChange(ctx, t, oldStatus, tenantID, statusChanged && !done)
	s.recordDescriptionChange(ctx, t, oldDescription)
	if oldDescription != t.Description {
		s.notifyContentChanged(ctx, t)
	} else if oldTitle != t.Title {
		s.endSettling(ctx, t)
	}
	if !stop && (oldTitle != t.Title || oldDescription != t.Description) {
		s.refreshHostedGoal(ctx, t)
	}
	s.notifyLinkFiles(ctx, t.ID, before.Links, t.Links)
	s.syncWake(ctx, t.ID, oldWake, t.WakeAt())
	s.finishParentMove(ctx, t, move)
	if !done && stands() {
		s.spawnNextOccurrence(ctx, t, oldStatus)
	}
	if t.Status == model.StatusDone && oldStatus != model.StatusDone && stands() {
		s.publishEvent(ctx, "task.completed", tenantID, shown, "dependency")
	}
	if !done && stands() {
		s.healMootQuestions(ctx, shown) // on the move to closed, and again on later updates if that write was lost
		t.Questions = shown.Questions
	}

	s.clearStaleOnChange(ctx, t, statusChanged)

	s.publishEvent(ctx, "task.updated", tenantID, shown, updatePanels(input, statusChanged, oldStatus, t.Status)...)
	if statusChanged && stands() {
		notify(ctx, s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeStatus, From: oldStatus, To: t.Status, Task: t})
	}
	s.announceAssignee(ctx, t, oldAssignee)
	// A direct close passes through review without handing over: no prod check run.
	if !input.Auto && !input.RestoresReview {
		s.startProdChecksOnReview(ctx, t, oldStatus)
	}
	if !input.RestoresReview {
		s.notifyReview(ctx, t, oldStatus)
	}

	if !done && stands() {
		s.settleParentAfterStatus(ctx, t, input, oldStatus)
	}

	logctx.L(ctx, s.log).Info("task updated", zap.String("key", t.Key), zap.String("tenantID", tenantID))
	if refused != nil {
		return nil, refused
	}
	return shown, nil
}

func (s *TaskService) requestHostedStop(ctx context.Context, id bson.ObjectID) {
	if s.stopHosted == nil {
		return
	}
	if err := s.stopHosted(ctx, id); err != nil {
		logctx.L(ctx, s.log).Warn("hosted stop deferred to run workflow", zap.String("task", id.Hex()), zap.Error(err))
	}
}
