package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// TierNotes builds the one line about a task's tier that an auto run's prompt
// carries (the tier in force and the paths of the other tiers). The task tier
// service implements it.
type TierNotes interface {
	RunNote(ctx context.Context, t *taskmodel.Task) (string, error)
}

// SetTierNotes turns the tier line on; without it runs carry none.
func (s *Runs) SetTierNotes(n TierNotes) { s.tiers = n }

// applyTierNote puts the tier line on the run. The line only helps the agent
// avoid a held merge, so a failure to build it is logged and the run starts
// without it rather than not starting.
func (s *Runs) applyTierNote(ctx context.Context, t *taskmodel.Task, r *model.Run) {
	if s.tiers == nil || r.Mode != model.ModeAuto {
		return
	}
	note, err := s.tiers.RunNote(ctx, t)
	if err != nil {
		s.cfg.Log.Warn("tier note for the run prompt failed", zap.String("task", t.Key), zap.Error(err))
		return
	}
	r.TierNote = note
}
