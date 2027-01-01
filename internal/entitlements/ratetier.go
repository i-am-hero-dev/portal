package entitlements

import (
	"context"
	"sync"
	"time"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/utc"
)

// TierSource tells a tenant's rate level (the user record in the hub). A
// tenant it does not know is simple.
type TierSource interface {
	RateTierOf(ctx context.Context, tenantID string) (model.RateTier, error)
}

// tierTTL is how long a level is remembered: the limiter asks on every
// request, and an owner's change must show within a person's patience, not
// instantly.
const tierTTL = 30 * time.Second

type tierEntry struct {
	tier    model.RateTier
	expires time.Time
}

// tierCache remembers levels for tierTTL; requests read it concurrently.
type tierCache struct {
	src TierSource
	now func() time.Time

	mu sync.RWMutex
	m  map[string]tierEntry
}

func newTierCache(src TierSource) *tierCache {
	return &tierCache{src: src, now: utc.Now, m: map[string]tierEntry{}}
}

// get returns the level of tenantID; a failed lookup is returned as the
// error with the simple level, so the caller can log it and still limit.
func (c *tierCache) get(ctx context.Context, tenantID string) (model.RateTier, error) {
	now := c.now()
	c.mu.RLock()
	e, ok := c.m[tenantID]
	c.mu.RUnlock()
	if ok && now.Before(e.expires) {
		return e.tier, nil
	}
	t, err := c.src.RateTierOf(ctx, tenantID)
	if err != nil {
		return model.RateSimple, err
	}
	t = t.Normalize()
	c.mu.Lock()
	c.m[tenantID] = tierEntry{tier: t, expires: now.Add(tierTTL)}
	c.mu.Unlock()
	return t, nil
}

// rpmFor is the requests a minute allowed on surface s for a tenant on plan
// limits e with rate level tier. Web always follows the plan. API and MCP
// follow the level when the plan says so (owner, free); the demo plan keeps
// its own lower numbers.
func rpmFor(e model.Entitlements, s surface, tier model.RateTier) int {
	if (s == surfaceAPI || s == surfaceMCP) && e.RateByTier {
		return tier.RPM()
	}
	return rpmOf(e, s)
}

// SetRateTiers registers where users' rate levels are read; wiring-time, like
// SetCounter. Without it every user is simple.
func (s *Service) SetRateTiers(src TierSource) { s.tiers = newTierCache(src) }

// RateTier is the rate level of tenantID (cached 30 s). Simple when no source
// is registered; a failed lookup returns simple with the error.
func (s *Service) RateTier(ctx context.Context, tenantID string) (model.RateTier, error) {
	if s.tiers == nil {
		return model.RateSimple, nil
	}
	return s.tiers.get(ctx, tenantID)
}
