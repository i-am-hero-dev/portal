package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
)

// signal tells the workflow about a change. A lost signal only delays the
// workflow until its next deadline check, so it is logged, not returned.
func (s *Runs) signal(ctx context.Context, r *model.Run) {
	s.changed(r)
	if err := s.cfg.Workflows.Signal(ctx, r); err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("signal run workflow", zap.String("run", r.ID.Hex()), zap.Error(err))
	}
}

// Over does for a run that another package ended by its own conditional write (a repair
// run refused or failed before its agent started) what every end of a run does here:
// revoke its MCP token, and tell open pages and the run's workflow. Safe to call twice.
func (s *Runs) Over(ctx context.Context, r *model.Run) {
	s.revokeToken(ctx, r)
	s.signal(ctx, r)
}
