package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// RevokePerson revokes every key a person has to a tenant, those of their agent
// runs and computers too. A refresh cannot renew a revoked key.
func (s *MongoStorage) RevokePerson(ctx context.Context, tenantID, userID string, at time.Time) (int, error) {
	if tenantID == "" || userID == "" || tenantID == userID {
		return 0, fmt.Errorf("revoke a person's keys: tenant %q of person %q is not a shared one", tenantID, userID)
	}
	res, err := s.coll.UpdateMany(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "userID", Value: userID}, {Key: fieldRevokedAt, Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("revoke a person's keys: %w", err)
	}
	return int(res.ModifiedCount), nil
}
