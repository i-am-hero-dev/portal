package service

import (
	"context"

	"go.uber.org/zap"
	"iamhero.dev/internal/runner/model"
)

// signal tells the workflow about a change. A lost signal only delays the
// workflow until its next deadline check, so it is logged, not returned.
func (s *Runs) signal(ctx context.Context, r *model.Run) {
	s.changed(r)
	if err := s.cfg.Workflows.Signal(ctx, r); err != nil {
		s.cfg.Log.Warn("signal run workflow", zap.String("run", r.ID.Hex()), zap.Error(err))
	}
}
