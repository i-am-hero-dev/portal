package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/mg"
)

// scoped is the filter every tasks-collection query starts from: the tenant
// (panics without one, as MustWithTenant) plus the area scope of an
// area-limited API token, so such a token cannot read or change tasks of
// projects outside its areas — they look missing.
func scoped(ctx context.Context, filter bson.D) bson.D {
	return areascope.TaskFilter(ctx, mg.MustWithTenant(ctx, filter))
}
