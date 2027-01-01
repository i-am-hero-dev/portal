package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// scoped is the filter every tasks-collection query starts from: the tenant
// plus the area scope of an area-limited API token, so such a token cannot
// read or change tasks of projects outside its areas — they look missing.
//
// Without a tenant it returns a filter that matches nothing: a Temporal
// activity has no HTTP session, and a panic there crashes the worker, while
// mg.WithTenant alone would leave the filter open to every tenant's tasks.
// The query then finds nothing (an update reports "not found") instead of
// touching anything.
func scoped(ctx context.Context, filter bson.D) bson.D {
	if tenant.Get(ctx) == "" {
		return bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: bson.A{}}}}}
	}
	return areascope.TaskFilter(ctx, mg.WithTenant(ctx, filter))
}

// scopedChecked is scoped for the paths a Temporal activity reaches: a worker
// has no HTTP session, and a panic there crashes the whole worker. Without a
// tenant it returns an error and the caller does not query; mg.WithTenant on
// its own would return the filter untouched and match every tenant's tasks,
// so the check is made here before it.
func scopedChecked(ctx context.Context, filter bson.D) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	return areascope.TaskFilter(ctx, mg.WithTenant(ctx, filter)), nil
}
