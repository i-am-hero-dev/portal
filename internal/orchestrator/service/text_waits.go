package service

import (
	"context"
	"errors"

	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

// textWait asks the hand-out what of the text of the task keeps it back, "" for nothing.
// What cannot be asked is left to assign_task, which refuses by itself.
func (s *Service) textWait(ctx context.Context, set *model.Settings, key string) model.TextWait {
	if s.cfg.HandOuts == nil {
		return ""
	}
	ctx = actor.WithOwner(ctx, set.OwnerID)
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err == nil {
		err = s.cfg.HandOuts.MayStart(ctx, t)
	}
	var wait *taskread.TextWait
	switch {
	case errors.As(err, &wait) && wait.Being:
		return model.TextBeingRead
	case wait != nil:
		return model.TextUnread
	case err != nil && !errors.Is(err, orchestrator.ErrTakenMeanwhile):
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: not known whether a text was read", zap.String("task_key", key), zap.Error(err))
	}
	return ""
}

// markTexts marks the events that would have the run hand a task out.
func (s *Service) markTexts(ctx context.Context, set *model.Settings, events []model.Event) {
	for i := range events {
		e := &events[i]
		if e.Kind == model.EventNobody || e.Kind == model.EventReady && e.Unheld {
			e.Reading = s.textWait(ctx, set, e.TaskKey)
		}
	}
}

// markNobody marks as much of the list of the tasks that nobody has as a message can name.
func (s *Service) markNobody(ctx context.Context, set *model.Settings, tasks []orchestrator.Unassigned) {
	for i := range tasks[:min(len(tasks), maxNamedNobody)] {
		if t := &tasks[i]; !t.Settle {
			t.Reading = s.textWait(ctx, set, t.TaskKey)
		}
	}
}
