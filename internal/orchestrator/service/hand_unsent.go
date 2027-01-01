package service

import (
	"context"
	"errors"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// sendUnsent sends the messages of work that was assigned while its message was lost.
// While a step of a critical task has nobody only critical work is sent, as only that is given.
func (s *Service) sendUnsent(ctx context.Context, set *model.Settings, now time.Time, critical, unsure bool) (freed bool, _ error) {
	unsent, err := s.cfg.Events.UnsentWork(ctx, set.ProjectID, now)
	if err != nil {
		return false, err
	}
	var errs []error
	for i := range unsent {
		if unsure && unsent[i].Task.Priority != taskmodel.PriorityCritical {
			continue // the critical tasks were not read: neither send nor take back
		}
		// A failed check takes the assignment back: the session is free for other work then.
		unsent[i].Recheck = func(ctx context.Context, t *taskmodel.Task) error {
			if critical && t.Priority != taskmodel.PriorityCritical {
				return orchestrator.ErrTakenMeanwhile // a critical task comes first
			}
			err := s.stillFits(ctx, set, t.Assignment.SessionID, t, t.ID)
			if err == nil && t.Assignment.Settle == nil {
				err = s.underLimit(ctx, set, t)
			}
			if errors.Is(err, errSessionTaken) {
				return orchestrator.ErrTakenMeanwhile.Wrap(err) // a real no: taken back
			}
			return err
		}
		err := s.cfg.HandOuts.Send(ctx, &unsent[i])
		// Taken back, so it can be handed out again.
		freed = freed || errors.Is(err, orchestrator.ErrTakenMeanwhile) || errors.Is(err, orchestrator.ErrNotReached)
		if err != nil && !errors.Is(err, orchestrator.ErrTakenMeanwhile) && !errors.Is(err, orchestrator.ErrNotReached) && !errors.Is(err, errSessionTaken) {
			errs = append(errs, err)
		}
	}
	return freed, errors.Join(errs...)
}
