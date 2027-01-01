package service

import (
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/logctx"
)

// SetBaseMoves has b look at the open pull requests after a push to the default branch;
// call it before the webhook is served.
func (s *Service) SetBaseMoves(b delivery.BaseMoves) { s.baseMoves = b }

func (s *Service) baseMoved(t *target, p *delivery.Push) {
	if s.baseMoves == nil {
		return
	}
	if err := s.baseMoves.BaseMoved(t.ctx, t.route.ProjectID, p.Repo, p.After); err != nil {
		logctx.L(t.ctx, s.cfg.Logger).Warn("delivery: open pull requests not looked at after a push to the default branch", zap.String("repo", p.Repo), zap.String("project", t.route.ProjectKey), zap.Error(err))
	}
}
