package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// ownRecord matches a user's own document and nobody else's. A user document
// carries the user's own id as its tenantID (the personal tenant), so the
// filter is the id twice and not the request's tenant: inside a shared tenant
// the request's tenant is another one and would hide the profile from its own
// person. What keeps one person from reading another's is the check that id
// is the person behind the request (the signed-in user; with none known, the
// tenant, which was the person before shared tenants).
func ownRecord(ctx context.Context, oid bson.ObjectID, id string) (bson.D, error) {
	if id != actor.OwnerOr(ctx, tenant.MustGet(ctx)) {
		return nil, errx.NotFound("user not found")
	}
	return bson.D{{Key: "_id", Value: oid}, {Key: "tenantID", Value: id}}, nil
}
