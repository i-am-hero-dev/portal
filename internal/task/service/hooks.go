package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// SetCreateHook installs the hook called when a task is created.
func (s *TaskService) SetCreateHook(h task.CreateHook) { s.createHook = h }

// AddCreateHook adds a hook next to the one already installed: the tier
// prediction and the PRD review both start work from a new task.
func (s *TaskService) AddCreateHook(h task.CreateHook) {
	if s.createHook == nil {
		s.createHook = h
		return
	}
	s.createHook = task.CreateHooks{s.createHook, h}
}

// SetAnswerHook installs the hook called when a question with a Ref is answered.
func (s *TaskService) SetAnswerHook(h task.AnswerHook) { s.answerHook = h }

// notifyCreated tells the hook about the new task. A failure is logged and
// never fails the creation that already happened.
func (s *TaskService) notifyCreated(ctx context.Context, t *model.Task) {
	if s.createHook == nil {
		return
	}
	if err := s.createHook.OnCreate(ctx, t); err != nil {
		s.log.Warn("create hook failed", zap.String("key", t.Key), zap.Error(err))
	}
}

// notifyAnswered tells the hook about each stored answer to a question with a
// Ref. Unlike the other hooks its failure is returned: the owner just decided
// something (create these subtasks) and must see that it did not start. The
// answer itself is stored already, and the hook is safe to run again.
func (s *TaskService) notifyAnswered(ctx context.Context, t *model.Task, stored []model.Question) error {
	if s.answerHook == nil {
		return nil
	}
	// Every stored answer gets its turn: one failing must not leave the ones
	// after it unacted on, with no way to answer them again.
	var errs []error
	for i := range stored {
		if stored[i].Ref == "" {
			continue
		}
		if err := s.answerHook.OnAnswered(ctx, t, &stored[i]); err != nil {
			errs = append(errs, fmt.Errorf("your answer to %s is saved, but acting on it failed: %w", stored[i].ID, err))
		}
	}
	return errors.Join(errs...)
}
