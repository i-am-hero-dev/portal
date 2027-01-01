package mg

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// OwnerMatch matches what belongs to ownerID in tenantID. A record made before
// shared tenants names no owner: it is the person's whose tenant it is.
func OwnerMatch(tenantID, ownerID string) bson.E {
	if tenantID == ownerID {
		return bson.E{Key: "ownerID", Value: bson.D{{Key: "$in", Value: bson.A{ownerID, nil, ""}}}}
	}
	return bson.E{Key: "ownerID", Value: ownerID}
}

// MustWithOwner is MustWithTenant limited to what belongs to the person behind
// the request: for collections whose records are one person's even in a shared
// tenant.
func MustWithOwner(ctx context.Context, filter bson.D) bson.D {
	tid := tenant.MustGet(ctx)
	return append(MustWithTenant(ctx, filter), OwnerMatch(tid, actor.OwnerOr(ctx, tid)))
}

// OwnerOf is the person whose record a request writes: the value MustWithOwner
// later matches.
func OwnerOf(ctx context.Context) string {
	return actor.OwnerOr(ctx, tenant.MustGet(ctx))
}

// OwnedAnywhere limits filter to what belongs to the person behind the request
// in every tenant they work in, for caps and budgets that are the person's.
// Deliberately without the tenant filter: it reads nobody else's records.
func OwnedAnywhere(ctx context.Context, filter bson.D) bson.D {
	me := OwnerOf(ctx)
	return append(filter, bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: "ownerID", Value: me}},
		bson.D{{Key: "tenantID", Value: me}, OwnerMatch(me, me)},
	}})
}
