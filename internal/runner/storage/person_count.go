package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/mg"
)

// CountActiveOfPerson implements runner.Storage. A cap per tenant would grow with
// every tenant the person joins, so it counts in all of them.
func (s *MongoStorage) CountActiveOfPerson(ctx context.Context) (int64, error) {
	n, err := s.coll.CountDocuments(ctx, mg.OwnedAnywhere(ctx, bson.D{{Key: fieldRevokedAt, Value: nil}}))
	if err != nil {
		return 0, fmt.Errorf("count the person's runners: %w", err)
	}
	return n, nil
}
