package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// EnsureIndexes creates the required indexes on the agent_actions collection.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		// Primary listing: filter by tenantID + projectID, sort by startedAt.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "startedAt", Value: -1},
			},
		},
		// Status filtering within a tenant.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "status", Value: 1},
			},
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure agent action indexes: %w", err)
	}
	return nil
}
