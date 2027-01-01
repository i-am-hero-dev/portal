package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// CountActiveOfPerson implements apitoken.Storage. Deliberately not filtered by
// tenant: a cap per tenant would grow with every tenant the person joins. A key
// with no maker recorded is the person's whose tenant it is.
func (s *MongoStorage) CountActiveOfPerson(ctx context.Context) (int64, error) {
	me := actor.OwnerOr(ctx, tenant.MustGet(ctx))
	n, err := s.coll.CountDocuments(ctx, bson.D{
		{Key: fieldRevokedAt, Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "userID", Value: me}},
			bson.D{{Key: "tenantID", Value: me}, {Key: "userID", Value: nil}},
		}},
	})
	if err != nil {
		return 0, fmt.Errorf("count the person's api tokens: %w", err)
	}
	return n, nil
}
