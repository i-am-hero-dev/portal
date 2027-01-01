package entitlements

import (
	"time"

	"iamhero.dev/internal/billing/model"
)

// LimitFor and SurfaceOfPath let the limit-table test name a surface by a real
// request path.
func LimitFor(e model.Entitlements, s surface, t model.RateTier) int { return rpmFor(e, s, t) }

// SurfaceOfPath is the surface the router would assign to path.
func SurfaceOfPath(path string) surface { return surfaceOf(normPath(path)) }

// SetNow replaces the clock.
func (s *Service) SetNow(now func() time.Time) { s.now = now }

// CounterKey is the counter key of q for tenantID today.
func (s *Service) CounterKey(tenantID string, q Quota) string { return s.dayKey(tenantID, q) }
