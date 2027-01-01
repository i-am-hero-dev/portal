package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// notPending drops the tasks that wait for the message of their last assignment, before any
// session is looked at: such a task is due again whoever is free. again is when to look for
// one of them anew, zero when none waits. A task that cannot be asked about is dropped too.
func (s *Service) notPending(ctx context.Context, tasks []taskmodel.Task, now time.Time, failed func(string, error) time.Time) (rest []taskmodel.Task, again time.Time) {
	rest = slices.DeleteFunc(tasks, func(t taskmodel.Task) bool { //nolint:gocritic // a few
		err := s.cfg.HandOuts.Held(ctx, &t)
		switch {
		case errors.Is(err, orchestrator.ErrPending):
			again = sooner(again, now.Add(handRetry))
		case err != nil:
			again = sooner(again, failed("look for the message of "+t.Key, err))
		}
		return err != nil
	})
	return rest, again
}

// backsNotPending is notPending for backs, asked before the sessions are read: a lookup that
// takes the whole budget would otherwise leave the question unanswered. When it cannot be
// answered, nothing is written on the task: unsettled says so on the card.
func (s *Service) backsNotPending(ctx context.Context, backs []orchestrator.UnheldBack, now time.Time) (rest []orchestrator.UnheldBack, again time.Time, unsettled string) {
	rest = slices.DeleteFunc(backs, func(u orchestrator.UnheldBack) bool { //nolint:gocritic // a few
		err := s.cfg.HandOuts.Held(ctx, u.Task)
		if err == nil {
			return false
		}
		again = now.Add(handRetry)
		if !errors.Is(err, orchestrator.ErrPending) {
			logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: message of a back not looked for", zap.String("task", u.Task.Key), zap.Error(err))
			unsettled = backsWait
		}
		return true
	})
	return rest, again, unsettled
}
