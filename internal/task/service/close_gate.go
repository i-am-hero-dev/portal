package service

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// SetCloseGate installs the tier check made when a task becomes done. Without
// one (a process that wires none) closing follows the status rules only.
func (s *TaskService) SetCloseGate(g task.CloseGate) { s.closeGate = g }

// checkCloseGate refuses a move to done by anyone but a person when the
// task's tier asks for one. A person is the owner's browser session or a
// user-type token; an agent token and the system are not. It runs where the
// status is validated, so update_task, the API, the web Done button and the
// direct close all pass through it (the parent's auto-complete has its own
// call, below, because it never goes through Update).
func (s *TaskService) checkCloseGate(ctx context.Context, t *model.Task, input *task.UpdateInput) error {
	over, err := s.checkEpicGate(ctx, t, shownTo(ctx, input)) // a person is asked too
	if err != nil {
		return err
	}
	for _, b := range over { // stored by the write of done alone
		t.ConfirmQARounds(b.RoundID)
	}
	if err := s.checkOpenPulls(ctx, t); err != nil {
		return err
	}
	if err := s.checkCloseHold(ctx, t); err != nil {
		return err
	}
	if s.closeGate == nil || actor.FromContext(ctx, tenant.Get(ctx)).Type == actor.TypeUser {
		return nil
	}
	names, needed, err := s.closeGate.CloseNeedsPerson(ctx, t)
	if err != nil {
		// Closing must not be silently allowed when the tier cannot be read:
		// the gate exists to keep an agent from closing such a task.
		return fmt.Errorf("check the task tier before closing: %w", err)
	}
	if !needed {
		return nil
	}
	if len(names) == 0 {
		return errx.Forbidden("the tier of this task is not known yet (its diff, or the tier file of its repo, is being read or could not be read): a person closes it; an agent moves it to review")
	}
	return errx.Forbidden("tier " + strings.Join(names, ", ") + " needs a person to close this task: close it yourself in the browser or with a user token; an agent moves it to review")
}

// parentWaitsForPerson reports whether the parent must not auto-complete: its
// tier asks for a person, so it stays open after its last subtask closes and
// the owner closes it. A tier that cannot be read leaves the parent open too.
func (s *TaskService) parentWaitsForPerson(ctx context.Context, parent *model.Task) bool {
	if pulls, err := s.openPulls(ctx, parent); err != nil || len(pulls) > 0 {
		logctx.L(ctx, s.log).Info("parent waits for its pull requests", zap.String("key", parent.Key), zap.Strings("open", pulls), zap.Error(err))
		return true
	}
	if s.closeHold != nil {
		if why, err := s.closeHold.HoldsClose(ctx, parent); err != nil || why != "" {
			logctx.L(ctx, s.log).Info("parent waits for its review", zap.String("key", parent.Key), zap.String("why", why), zap.Error(err))
			return true
		}
	}
	if s.closeGate == nil {
		return false
	}
	names, needed, err := s.closeGate.CloseNeedsPerson(ctx, parent)
	if err != nil {
		logctx.L(ctx, s.log).Warn("parent auto-complete skipped: its tier could not be read", zap.String("key", parent.Key), zap.Error(err))
		return true
	}
	if needed {
		logctx.L(ctx, s.log).Info("parent waits for a person to close it", zap.String("key", parent.Key), zap.Strings("tier", names))
	}
	return needed
}

// SetHandOverGate installs what knows the projects that work through pull requests.
// Without it an agent moves a task to review like any other status.
func (s *TaskService) SetHandOverGate(g task.HandOverGate) { s.handOverGate = g }

// SetHandBackGate installs the check of a standing back on a move to review.
func (s *TaskService) SetHandBackGate(g task.HandBackGate) { s.handBackGate = g }

// checkHandOver refuses a move to review while a back stands, and an agent that moves a task
// there past report_progress. A direct close passes through review and hands nothing over.
func (s *TaskService) checkHandOver(ctx context.Context, t *model.Task, input *task.UpdateInput, oldStatus string) error {
	if t.Status != model.StatusReview || oldStatus == model.StatusReview {
		return nil
	}
	if input.RestoresReview || input.Auto {
		return nil
	}
	if s.handBackGate != nil && (!input.HandOverChecked || input.NoCommits) {
		if err := s.handBackGate.CheckHandBack(ctx, t, nil); err != nil {
			return err
		}
	}
	if actor.FromContext(ctx, tenant.Get(ctx)).Type != actor.TypeAgent || input.HandOverChecked || s.handOverGate == nil {
		return nil
	}
	return s.handOverGate.CheckMoveToReview(ctx, t, input.FromPage)
}

// SetReviewHook installs the hook called when a task moves to review.
func (s *TaskService) SetReviewHook(h task.ReviewHook) { s.reviewHook = h }

// markReview lets the hook mark the hand-over before the move to review is
// stored. Its failure refuses the move (the gate must never be open for a
// task in review); a task that is not moving to review is left alone.
func (s *TaskService) markReview(ctx context.Context, t *model.Task, oldStatus string) error {
	if s.reviewHook == nil || t.Status != model.StatusReview || oldStatus == model.StatusReview {
		return nil
	}
	if err := s.reviewHook.BeforeReview(ctx, t); err != nil {
		return fmt.Errorf("mark the hand-over of %s: %w", t.Key, err)
	}
	return nil
}

// notifyReview tells the hook that the task was handed over. A failure is
// logged and never fails the status change that already happened.
func (s *TaskService) notifyReview(ctx context.Context, t *model.Task, oldStatus string) {
	if s.reviewHook == nil || t.Status != model.StatusReview || oldStatus == model.StatusReview {
		return
	}
	if err := s.reviewHook.OnReview(ctx, t); err != nil {
		logctx.L(ctx, s.log).Warn("review hook failed", zap.String("key", t.Key), zap.Error(err))
	}
}
