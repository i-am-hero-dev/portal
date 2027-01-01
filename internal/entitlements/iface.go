// Package entitlements answers "what may this account use?" (HERO-260).
//
// The plan table lives in internal/billing/model (Plan, Entitlements). This
// package turns a tenant's plan into decisions: it caches the lookup, counts
// usage (active tokens, runners, webhooks, attachment bytes, today's runs
// and LLM calls) and refuses creation with a message a person can act on.
// It also holds the per-user rate limiter and its Fiber middleware.
//
// Every consumer takes the Checker interface and treats nil as "no limits",
// so tests and tools that do not wire plans behave as before.
package entitlements

import (
	"context"
	"time"

	"iamhero.dev/internal/billing/model"
)

// Feature is a yes/no entitlement.
type Feature string

// Features.
const (
	FeatureAPITokens Feature = "api_tokens" // API tokens and MCP keys
	FeaturePush      Feature = "push"       // web push notifications
)

// Resource is something an account holds a number of at once.
type Resource string

// Resources.
const (
	ResourceAPITokens Resource = "api_tokens"
	ResourceRunners   Resource = "runners"
	ResourceWebhooks  Resource = "webhooks"
)

// Quota is something an account may do a number of times per UTC day.
type Quota string

// Quotas.
const (
	QuotaAgentRuns  Quota = "agent_runs"
	QuotaProdChecks Quota = "prod_checks"
	QuotaLLMCalls   Quota = "llm_calls"
)

// Checker is what creation points call before they create something. Each
// method returns an errx.Forbidden whose text says what the plan allows and
// what to do about it, or nil. The tenant comes from ctx.
type Checker interface {
	// Require refuses when the plan does not include the feature.
	Require(ctx context.Context, f Feature) error
	// CheckCount refuses when the account already holds as many of r as
	// its plan allows (the caller is about to create one more).
	CheckCount(ctx context.Context, r Resource) error
	// Spend counts one use of q today and refuses when the daily cap is
	// reached; a refused call does not use up the quota.
	Spend(ctx context.Context, q Quota) error
	// CheckStorage refuses when adding addBytes of files or pages would pass
	// the plan's storage cap.
	CheckStorage(ctx context.Context, addBytes int64) error
}

// PlanSource tells which plan a tenant is on (the billing service).
type PlanSource interface {
	PlanOf(ctx context.Context, tenantID string) (model.Plan, error)
	// Payer returns the person whose plan a tenant is on and every tenant that
	// person owns: together they have the plan's amount once.
	Payer(ctx context.Context, tenantID string) (userID string, tenantIDs []string, err error)
}

// CountFunc counts what the person in ctx holds now, in all their tenants. The
// hub registers one per personal Resource, closing over the owning service, so
// this package imports none of those domains.
type CountFunc func(ctx context.Context) (int64, error)

// TenantsCountFunc counts what these tenants hold together: a shared Resource,
// or bytes of storage. It gets every tenant of one owner.
type TenantsCountFunc func(ctx context.Context, tenantIDs []string) (int64, error)

// Counters is the day counter store: Redis in the hub, memory in tests.
type Counters interface {
	// Incr adds one to key (creating it with ttl) and returns the new value.
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// Decr gives one back (a refused Spend).
	Decr(ctx context.Context, key string) error
	// Get reads key; a missing key is 0.
	Get(ctx context.Context, key string) (int64, error)
}
