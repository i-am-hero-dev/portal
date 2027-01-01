package mg

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/tenant"
)

// WithTenant prepends a tenantID filter to the given bson.D filter.
// If the tenant ID is empty (e.g., auth-exempt paths), returns the filter unchanged.
// Note: prepending via append(new, old...) always allocates a new backing array,
// so the caller's original filter slice is never mutated.
func WithTenant(ctx context.Context, filter bson.D) bson.D {
	tid := tenant.Get(ctx)
	if tid == "" {
		return filter
	}
	return append(bson.D{{Key: "tenantID", Value: tid}}, filter...)
}

// MustWithTenant prepends a tenantID filter to the given bson.D filter.
// Panics if the tenant ID is missing — use only in storage methods behind RequireAuth.
func MustWithTenant(ctx context.Context, filter bson.D) bson.D {
	tid := tenant.MustGet(ctx)
	return append(bson.D{{Key: "tenantID", Value: tid}}, filter...)
}
