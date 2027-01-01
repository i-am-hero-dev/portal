package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// EnsureIndexes creates the required indexes on the thoughts collection.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		// Primary listing: filter by tenantID + projectID, sort by createdAt.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "createdAt", Value: -1},
			},
		},
		// The inbox: the tenant's thoughts without a project, newest first.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "createdAt", Value: -1},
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
		return fmt.Errorf("ensure thought indexes: %w", err)
	}
	return nil
}
