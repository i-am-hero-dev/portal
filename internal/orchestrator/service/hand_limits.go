package service

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// mayGet is nil while the setting of the hand-out lets this task go out as work.
func (s *Service) mayGet(ctx context.Context, set *model.Settings, t *taskmodel.Task) error {
	switch set.HandOut {
	case model.HandOutOff:
		return orchestrator.ErrTakenMeanwhile
	case model.HandOutGoal:
		in, err := s.cfg.Events.InSubtree(ctx, set.ProjectID, set.Goal, t.ID)
		if err != nil || in {
			return err
		}
		return orchestrator.ErrTakenMeanwhile
	}
	return nil
}

// startable is HandOuts.MayStart within the setting: critical work that the hand-out will
// not give must not hold back the work that it may give. A back is not limited by it.
func (s *Service) startable(set *model.Settings, c *scan) func(context.Context, *taskmodel.Task) error {
	return func(ctx context.Context, t *taskmodel.Task) error {
		err := s.mayGet(ctx, set, t)
		if errors.Is(err, orchestrator.ErrTakenMeanwhile) {
			work, werr := s.scanned(ctx, set.ProjectID, s.now(), c)
			if werr != nil || slices.ContainsFunc(work, func(w taskmodel.Task) bool { return w.ID == t.ID }) {
				return cmp.Or(werr, err)
			}
		} else if err != nil {
			return err
		}
		return s.cfg.HandOuts.MayStart(ctx, t)
	}
}

// notPaused is asked right before the write: a refusal may have come in during the look.
func (s *Service) notPaused(ctx context.Context, session string) error {
	paused, err := s.cfg.Events.Paused(ctx, []string{session}, s.now())
	if err == nil && len(paused) > 0 {
		err = errSessionTaken
	}
	return err
}
