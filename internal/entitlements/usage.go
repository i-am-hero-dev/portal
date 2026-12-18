package entitlements

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/tenant"
)

// Usage is what the "Plan & limits" panel shows: the plan, its limits and
// how much of each the account uses now.
type Usage struct {
	Plan         model.Plan
	Entitlements model.Entitlements
	// RateTier is the user's request-rate level for API and MCP.
	RateTier model.RateTier

	APITokens, Runners, Webhooks int64
	AgentRunsToday               int64
	ProdChecksToday              int64
	LLMCallsToday                int64
	StorageMB                    int64
}

// Usage reads the plan and the current usage of the tenant in ctx. A counter
// that fails to read shows as 0 and is logged: the panel is read-only
// information and must not break the billing page.
func (s *Service) Usage(ctx context.Context) (*Usage, error) {
	tenantID := tenant.Get(ctx)
	if tenantID == "" {
		return nil, fmt.Errorf("entitlements usage: no tenant in context")
	}
	acc, err := s.Lookup(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	u := &Usage{Plan: acc.Plan, Entitlements: acc.Entitlements}
	if u.RateTier, err = s.RateTier(ctx, tenantID); err != nil {
		s.log.Warn("usage rate level failed", zap.Error(err))
	}
	for r, dst := range map[Resource]*int64{
		ResourceAPITokens: &u.APITokens, ResourceRunners: &u.Runners, ResourceWebhooks: &u.Webhooks,
	} {
		f, ok := s.counts[r]
		if !ok {
			continue
		}
		if *dst, err = f(ctx); err != nil {
			s.log.Warn("usage count failed", zap.String("resource", string(r)), zap.Error(err))
		}
	}
	for q, dst := range map[Quota]*int64{
		QuotaAgentRuns: &u.AgentRunsToday, QuotaProdChecks: &u.ProdChecksToday, QuotaLLMCalls: &u.LLMCallsToday,
	} {
		if *dst, err = s.counters.Get(ctx, s.dayKey(tenantID, q)); err != nil {
			s.log.Warn("usage quota read failed", zap.String("quota", string(q)), zap.Error(err))
		}
	}
	if s.storageUsed != nil {
		bytes, serr := s.storageUsed(ctx)
		if serr != nil {
			s.log.Warn("usage storage failed", zap.Error(serr))
		}
		u.StorageMB = bytes >> 20
	}
	return u, nil
}
