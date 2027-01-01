package service

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
)

// SetLimits turns on the history of each profile's usage; without it the
// numbers are only the latest ones in the runner's status.
func (s *Service) SetLimits(l claudelimits.Storage) { s.limits = l }

// cleanLimits repairs what the runner said about each profile's limits, with
// the hub's clock (see claudelimits.Limits.Clean).
func cleanLimits(profiles []model.Profile, now time.Time) {
	for i := range profiles {
		profiles[i].Limits = profiles[i].Limits.Clean(now)
	}
}

// recordLimits stores the usage each profile reported in this hello. It is a
// history for the forecast, not part of "the runner is alive": a failing store
// is logged and never fails the hello. The tenant is the runner's own; the
// profile name was cleaned with the status.
func (s *Service) recordLimits(ctx context.Context, r *model.Runner, profiles []model.Profile, now time.Time) {
	if s.limits == nil {
		return
	}
	readings := make([]claudelimits.Reading, 0, len(profiles))
	for i := range profiles {
		p := &profiles[i]
		if !p.Limits.Empty() {
			readings = append(readings, claudelimits.Reading{Profile: p.Name, Limits: p.Limits})
		}
	}
	if len(readings) == 0 {
		return
	}
	if err := s.limits.RecordChanged(ctx, r.TenantID, r.ID, readings, now); err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("record claude limits", zap.String("runner", r.ID.Hex()), zap.Error(err))
	}
}
