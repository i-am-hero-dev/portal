package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
)

// renewsClaim reports whether an event of this kind proves the agent is
// still working. Stop (the turn ended) and SessionEnd (the session is gone)
// do not: the lease should lapse after them so the task frees up.
func renewsClaim(hookEvent string) bool {
	return hookEvent != model.HookStop && hookEvent != model.HookSessionEnd
}

// renewClaim extends the claim of the task the event belongs to. A failure
// is logged, never returned: the event itself is already stored and a
// missed renewal only means the agent has to claim again.
func (s *Service) renewClaim(ctx context.Context, b *model.Binding) {
	if s.cfg.Renewer == nil {
		return
	}
	if _, err := s.cfg.Renewer.RenewClaimFromSession(ctx, b.TaskID.Hex()); err != nil {
		s.cfg.Logger.Warn("renew claim from hook event", zap.String("task", b.TaskKey), zap.Error(err))
	}
}
