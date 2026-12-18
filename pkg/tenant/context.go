// Package tenant provides context-based tenant ID management.
package tenant

import "context"

type ctxKey struct{}

// Set stores the tenant ID in the context.
func Set(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, ctxKey{}, tenantID)
}

// Get retrieves the tenant ID from the context.
// Returns empty string if not set.
func Get(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKey{}).(string); ok {
		return v
	}
	return ""
}

// MustGet retrieves the tenant ID from the context or panics.
// Use only in middleware-protected paths where tenant is guaranteed.
func MustGet(ctx context.Context) string {
	v := Get(ctx)
	if v == "" {
		panic("tenant: missing tenant ID in context")
	}
	return v
}
