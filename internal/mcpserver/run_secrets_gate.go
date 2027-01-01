package mcpserver

import (
	"context"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/tenant"
)

// SecretRunChecker says whether a run's lease carried run secrets (HERO-267).
type SecretRunChecker interface {
	RunHadSecrets(ctx context.Context, tenantID, runID string) (bool, error)
}

// secretTaint says whether a task created now must keep its webhooks to ids
// only (HERO-290): it is made by a run that got run secrets, and its
// title or description may carry one. What a run may create at all is the
// run gate's and the task's run scope's call (owner, 2026-12-04); this only
// decides what leaves through webhooks. Fails closed: no checker or a
// failed lookup taints.
func (s *Server) secretTaint(ctx context.Context) bool {
	tok := tokenhandlers.TokenFromContext(ctx)
	if tok == nil || !tok.IsRun() {
		return false
	}
	if s.cfg.SecretRuns == nil {
		return true
	}
	had, err := s.cfg.SecretRuns.RunHadSecrets(ctx, tenant.MustGet(ctx), tok.RunID)
	return err != nil || had
}
