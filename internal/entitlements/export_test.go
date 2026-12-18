package entitlements

import "iamhero.dev/internal/billing/model"

// LimitFor and SurfaceOfPath let the limit-table test name a surface by a real
// request path.
func LimitFor(e model.Entitlements, s surface, t model.RateTier) int { return rpmFor(e, s, t) }

// SurfaceOfPath is the surface the router would assign to path.
func SurfaceOfPath(path string) surface { return surfaceOf(normPath(path)) }
