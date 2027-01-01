package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/logctx"
)

// renewsClaim reports whether an event proves the agent is still working. A Stop,
// a SessionEnd and a compaction do not: the lease should lapse and free the task.
func renewsClaim(h *model.Hook) bool {
	return h.HookEvent != model.HookStop && h.HookEvent != model.HookSessionEnd && !h.AfterCompaction
}

// renewClaim extends the claim of the task the event belongs to. A failure
// is logged, never returned: the event itself is already stored and a
// missed renewal only means the agent has to claim again.
func (s *Service) renewClaim(ctx context.Context, b *model.Binding) {
	if s.cfg.Renewer == nil {
		return
	}
	if _, err := s.cfg.Renewer.RenewClaimFromSession(ctx, b.TaskID.Hex()); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("renew claim from hook event", zap.String("task", b.TaskKey), zap.Error(err))
	}
}
