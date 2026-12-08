package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// Projects returns a migration that creates indexes for the projects collection.
func Projects(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     3,
		Description: "create projects collection indexes",
		Up: func(ctx context.Context) error {
			coll := session.Collection("projects")

			indexes := []mongo.IndexModel{
				{
					Keys: bson.D{{Key: "tenantID", Value: 1}},
				},
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "name", Value: 1},
					},
					Options: options.Index().
						SetUnique(true).
						SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
				},
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "deletedAt", Value: 1},
					},
				},
			}

			_, err := mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create project indexes: %w", err)
			}
			return nil
		},
	}
}
