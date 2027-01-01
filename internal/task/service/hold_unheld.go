package service

import (
	"context"
	"fmt"
	"time"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const unheldLine = model.NobodyHoldsIt

// returnUnheld is for a task that just came back from hold. Work in progress that nobody holds
// is handed out by nothing, so it goes to todo. The write then holds only while no claim does.
func (s *TaskService) returnUnheld(ctx context.Context, t *model.Task, now time.Time) (bool, error) {
	if t.Status != model.StatusInProgress || t.Claim.ActiveAt(now) {
		return false, nil
	}
	if s.sentBacks != nil {
		back, err := s.sentBacks.SentBack(ctx, t)
		if err != nil {
			return false, fmt.Errorf("read the backs of an unheld task: %w", err)
		}
		if back {
			return false, nil
		}
	}
	proj, err := s.projectStorage.FindByID(ctx, t.ProjectID)
	if err != nil {
		return false, fmt.Errorf("load the project of an unheld task: %w", err)
	}
	if wf := proj.Settings.StatusWorkflow; wf != nil && !wf.HasStatus(model.StatusTodo) {
		return false, nil
	}
	systemMove(t, model.StatusTodo, unheldLine)
	t.PendingClaim = &model.ClaimGuard{At: now}
	return true, nil
}

// SetSentBacks sets that reader. Call it before the first change.
func (s *TaskService) SetSentBacks(b task.SentBacks) { s.sentBacks = b }

// liftLeavesUnheld is returnUnheld for a lift by hand, which ends the hold without a settling.
// A status given in the same call wins.
func (s *TaskService) liftLeavesUnheld(ctx context.Context, t *model.Task, in *task.UpdateInput) (bool, error) {
	now := utc.Now()
	if in.LiftHold == nil || in.Status != nil {
		return false, nil
	}
	moved, err := s.returnUnheld(ctx, t, now)
	if moved {
		t.LogHold(model.HeldChange{At: now, By: "system", Ended: true, Text: unheldLine})
	}
	return moved, err
}
