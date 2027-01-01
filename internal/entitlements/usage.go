package entitlements

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Usage is what the "Plan & limits" panel shows: the plan, its limits and
// how much of each the account uses now.
type Usage struct {
	Plan model.Plan
	// Entitlements are the limits that apply here: in a shared tenant those of
	// its plan for what is shared, and of the person's own plan for the rest.
	Entitlements model.Entitlements
	// OwnPlan is the person's own plan in a shared tenant, "" in a personal one.
	OwnPlan model.Plan
	// Tenants is how many tenants share the plan's files, webhooks and production
	// checks: all that its owner has. Those counts are of all of them together.
	Tenants int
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
	person := actor.OwnerOr(ctx, tenantID)
	if person != tenantID {
		own, oerr := s.Lookup(ctx, person)
		if oerr != nil {
			return nil, oerr
		}
		u.OwnPlan, u.Entitlements = own.Plan, own.Entitlements
		u.Entitlements.MaxStorageMB = acc.Entitlements.MaxStorageMB
		u.Entitlements.MaxWebhooks = acc.Entitlements.MaxWebhooks
		u.Entitlements.MaxProdChecksPerDay = acc.Entitlements.MaxProdChecksPerDay
	}
	if u.RateTier, err = s.RateTier(ctx, person); err != nil {
		logctx.L(ctx, s.log).Warn("usage rate level failed", zap.Error(err))
	}
	payer, tenantIDs, err := s.plans.Payer(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("tenants on the plan: %w", err)
	}
	u.Tenants = len(tenantIDs)
	if f, ok := s.tenantCounts[ResourceWebhooks]; ok {
		if u.Webhooks, err = f(ctx, tenantIDs); err != nil {
			logctx.L(ctx, s.log).Warn("usage count failed", zap.String("resource", string(ResourceWebhooks)), zap.Error(err))
		}
	}
	for r, dst := range map[Resource]*int64{ResourceAPITokens: &u.APITokens, ResourceRunners: &u.Runners} {
		f, ok := s.counts[r]
		if !ok {
			continue
		}
		if *dst, err = f(ctx); err != nil {
			logctx.L(ctx, s.log).Warn("usage count failed", zap.String("resource", string(r)), zap.Error(err))
		}
	}
	for q, dst := range map[Quota]*int64{
		QuotaAgentRuns: &u.AgentRunsToday, QuotaProdChecks: &u.ProdChecksToday, QuotaLLMCalls: &u.LLMCallsToday,
	} {
		id := payer
		if q.personal() {
			id = person
		}
		if *dst, err = s.counters.Get(ctx, s.dayKey(id, q)); err != nil {
			logctx.L(ctx, s.log).Warn("usage quota read failed", zap.String("quota", string(q)), zap.Error(err))
		}
	}
	if s.storageUsed != nil {
		bytes, serr := s.storageUsed(ctx, tenantIDs)
		if serr != nil {
			logctx.L(ctx, s.log).Warn("usage storage failed", zap.Error(serr))
		}
		u.StorageMB = bytes >> 20
	}
	return u, nil
}
