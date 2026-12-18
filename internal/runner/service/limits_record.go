package service

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner/model"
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
	for i := range profiles {
		p := &profiles[i]
		if p.Limits.Empty() {
			continue
		}
		if err := s.limits.Record(ctx, r.TenantID, r.ID, p.Name, p.Limits, now); err != nil {
			s.cfg.Log.Warn("record claude limits", zap.String("runner", r.ID.Hex()), zap.Error(err))
		}
	}
}
