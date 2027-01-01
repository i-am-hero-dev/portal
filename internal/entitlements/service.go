package entitlements

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// DefaultCacheTTL is how long a tenant's plan is remembered. A plan change
// takes effect on this instance at once (SetPlan callers use Invalidate) and
// on the others within this time; short enough to be invisible to a person,
// long enough that the rate limiter does not read Mongo on every request.
const DefaultCacheTTL = 30 * time.Second

// dayTTL keeps a day counter past midnight UTC so a slow clock or a request
// that straddles the day boundary cannot see the key vanish early.
const dayTTL = 48 * time.Hour

// Config holds the dependencies of Service.
type Config struct {
	Plans    PlanSource
	Counters Counters
	Logger   *zap.Logger
	// CacheTTL defaults to DefaultCacheTTL.
	CacheTTL time.Duration
}

// Validate checks the required dependencies.
func (c *Config) Validate() error {
	if c.Plans == nil || c.Counters == nil || c.Logger == nil {
		return errors.New("entitlements: plans, counters and logger are required")
	}
	return nil
}

// Option customises Service.
type Option func(*Service)

// WithClock replaces the clock; tests use it to cross midnight and expire
// the cache.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// SetCounter registers how to count what a person holds of r. Without it a
// resource is not enforced (nothing to compare the cap with). Called while
// the hub wires services, before it serves requests, so the map needs no lock.
func (s *Service) SetCounter(r Resource, f CountFunc) { s.counts[r] = f }

// SetTenantsCounter is SetCounter for a resource the members of a tenant share.
func (s *Service) SetTenantsCounter(r Resource, f TenantsCountFunc) { s.tenantCounts[r] = f }

// SumStorage adds up what several places store.
func SumStorage(parts ...TenantsCountFunc) TenantsCountFunc {
	return func(ctx context.Context, tenantIDs []string) (int64, error) {
		var sum int64
		for _, part := range parts {
			n, err := part(ctx, tenantIDs)
			if err != nil {
				return 0, err
			}
			sum += n
		}
		return sum, nil
	}
}

// SetStorageUsed registers how to measure the bytes of files and pages; same
// wiring-time rule as SetCounter.
func (s *Service) SetStorageUsed(f TenantsCountFunc) { s.storageUsed = f }

// Account is a tenant's plan and its limits.
type Account struct {
	Plan         model.Plan
	Entitlements model.Entitlements
}

type cacheEntry struct {
	acc     Account
	expires time.Time
}

// Service implements Checker on top of the billing plan source.
type Service struct {
	plans        PlanSource
	counters     Counters
	log          *zap.Logger
	ttl          time.Duration
	now          func() time.Time
	counts       map[Resource]CountFunc        // personal resources
	tenantCounts map[Resource]TenantsCountFunc // shared ones
	storageUsed  TenantsCountFunc
	tiers        *tierCache // nil until SetRateTiers

	// mu guards cache: requests read it concurrently.
	mu    sync.RWMutex
	cache map[string]cacheEntry
}

var _ Checker = (*Service)(nil)

// New creates the service.
func New(cfg Config, opts ...Option) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Service{
		plans: cfg.Plans, counters: cfg.Counters, log: cfg.Logger.Named("entitlements"),
		ttl: cfg.CacheTTL, now: utc.Now, counts: map[Resource]CountFunc{}, tenantCounts: map[Resource]TenantsCountFunc{}, cache: map[string]cacheEntry{},
	}
	if s.ttl <= 0 {
		s.ttl = DefaultCacheTTL
	}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// Lookup returns the plan and limits of tenantID, cached for the TTL.
func (s *Service) Lookup(ctx context.Context, tenantID string) (Account, error) {
	now := s.now()
	s.mu.RLock()
	e, ok := s.cache[tenantID]
	s.mu.RUnlock()
	if ok && now.Before(e.expires) {
		return e.acc, nil
	}
	plan, err := s.plans.PlanOf(ctx, tenantID)
	if err != nil {
		return Account{}, fmt.Errorf("entitlements lookup: %w", err)
	}
	acc := Account{Plan: plan, Entitlements: plan.Entitlements()}
	s.mu.Lock()
	s.cache[tenantID] = cacheEntry{acc: acc, expires: now.Add(s.ttl)}
	s.mu.Unlock()
	return acc, nil
}

// Entitlements returns the limits of tenantID (HERO-260).
func (s *Service) Entitlements(ctx context.Context, tenantID string) (model.Entitlements, error) {
	acc, err := s.Lookup(ctx, tenantID)
	return acc.Entitlements, err
}

// Invalidate forgets the cached plan of tenantID (after a plan change).
func (s *Service) Invalidate(tenantID string) {
	s.mu.Lock()
	delete(s.cache, tenantID)
	s.mu.Unlock()
}

// account resolves whose plan applies in ctx. What the members of a shared
// tenant share (files, webhooks, production checks) is on the tenant's plan,
// which is its owner's, and counted across all tenants that owner has; what is one person's (keys, runners, runs, AI calls,
// push) is on that person's own plan and counted across all their tenants. In a
// personal tenant the two are the same. No tenant means system work (a
// workflow, a webhook) that no plan applies to: allowed.
func (s *Service) account(ctx context.Context, personal bool) (acc Account, id string, ok bool, err error) {
	id = tenant.Get(ctx)
	if id == "" {
		return Account{}, "", false, nil
	}
	if personal {
		id = actor.OwnerOr(ctx, id)
	}
	acc, err = s.Lookup(ctx, id)
	return acc, id, err == nil, err
}

// personal reports whether the resource is one person's.
func (r Resource) personal() bool { return r == ResourceAPITokens || r == ResourceRunners }

// personal reports whether the quota is one person's.
func (q Quota) personal() bool { return q == QuotaAgentRuns || q == QuotaLLMCalls }

// dayKey is the counter of q for a person (whose plan it is) on the current UTC day.
func (s *Service) dayKey(userID string, q Quota) string {
	return fmt.Sprintf("ent:q:%s:%s:%s", userID, q, s.now().UTC().Format("20060102"))
}
