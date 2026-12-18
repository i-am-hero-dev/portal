// Package apps — hub_entitlements.go wires plans and limits (HERO-260): the
// entitlements service, its usage counters, the guards on the creation points
// and the per-user rate limiter. Kept apart from hub.go so a reviewer sees
// every place a plan can refuse something on one page.
package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/demo"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/page"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/tenant"
)

// wireEntitlements builds the entitlements service on the billing plans and
// Redis day counters. The per-resource counters are registered later, by
// the wire* helpers below, once the services they count exist.
func wireEntitlements(plans billing.PlanService, rdb *redis.Client, log *zap.Logger) (*entitlements.Service, error) {
	svc, err := entitlements.New(entitlements.Config{
		Plans: plans, Counters: entitlements.NewRedisCounters(rdb), Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("init entitlements: %w", err)
	}
	return svc, nil
}

// rateLimitMiddleware is the per-user limiter for web, /api and /mcp. It must
// be registered after the auth middlewares (it keys on tenant and actor).
func rateLimitMiddleware(ents *entitlements.Service, rdb *redis.Client, log *zap.Logger, onRefused func(limiter, keyKind string)) fiber.Handler {
	// The demo account is one user for every visitor: its sessions are counted
	// one by one (HERO-259).
	return entitlements.RateLimit(ents, entitlements.NewRedisRateLimiter(rdb), log.Named("ratelimit"),
		entitlements.WithVisitorKey(demo.VisitorKey), entitlements.WithOnRefused(onRefused))
}

// wireServiceEntitlements hooks the plan into the services built in NewHub
// and registers what to count for each capped resource.
func wireServiceEntitlements(ents *entitlements.Service, tokens *service.Service, webhooks *webhook.Service, att *attachment.Service, pages *page.Service) {
	tokens.SetEntitlements(ents)
	ents.SetCounter(entitlements.ResourceAPITokens, func(ctx context.Context) (int64, error) {
		// Active tokens only: revoked ones no longer count, and the
		// assistant's per-turn tokens are revoked as soon as the turn ends.
		list, err := tokens.List(ctx)
		return int64(len(list)), err
	})
	// Webhooks are nil without a valid ENCRYPTION_KEY (wireWebhooks turns
	// them off in such dev setups); the hub must still start (HERO-303: the
	// browser check found it crashing here).
	if webhooks != nil {
		webhooks.SetEntitlements(ents)
		ents.SetCounter(entitlements.ResourceWebhooks, webhooks.Count)
	}
	att.WithEntitlements(ents)
	pages.WithEntitlements(ents)
	// One storage cap covers both: files on tasks and pages an agent published.
	ents.SetStorageUsed(func(ctx context.Context) (int64, error) {
		files, err := att.StorageUsed(ctx)
		if err != nil {
			return 0, err
		}
		pg, err := pages.StorageUsed(ctx)
		return files + pg, err
	})
}

// wireRunnerEntitlements does the same for the runner services (built inside
// wireRunners): the runner cap and the daily agent-run allowance.
func wireRunnerEntitlements(ents *entitlements.Service, svc *runnersvc.Service, runs *runnersvc.Runs) {
	svc.SetEntitlements(ents)
	runs.SetEntitlements(ents)
	ents.SetCounter(entitlements.ResourceRunners, func(ctx context.Context) (int64, error) {
		list, err := svc.List(ctx)
		return int64(len(list)), err
	})
}

// quotaProdChecks counts every start of the @prod checks (on demand and on
// review) against the plan's daily allowance. A refused start returns the
// plan error, which the caller shows or logs.
type quotaProdChecks struct {
	inner task.ProdCheckStarter
	ents  entitlements.Checker
}

var _ task.ProdCheckStarter = quotaProdChecks{}

// Start implements task.ProdCheckStarter.
func (q quotaProdChecks) Start(ctx context.Context, tenantID, taskID string, wait bool) (passed, failed int, err error) {
	if err = q.ents.Spend(tenant.Set(ctx, tenantID), entitlements.QuotaProdChecks); err != nil {
		return 0, 0, err
	}
	return q.inner.Start(ctx, tenantID, taskID, wait)
}

// quotaPlanning counts one AI call per planning run against the plan before
// the planning workflow starts; the planning LLM calls themselves run in the
// waiter, which has no request to refuse.
type quotaPlanning struct {
	inner agent.TierChecker
	ents  entitlements.Checker
}

var _ agent.TierChecker = quotaPlanning{}

// CanUsePlanning implements agent.TierChecker.
func (q quotaPlanning) CanUsePlanning(ctx context.Context) (bool, error) {
	ok, err := q.inner.CanUsePlanning(ctx)
	if err != nil || !ok {
		return ok, err
	}
	if err := q.ents.Spend(ctx, entitlements.QuotaLLMCalls); err != nil {
		return false, err
	}
	return true, nil
}
