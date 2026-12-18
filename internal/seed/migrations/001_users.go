// Package migrations provides database migration functions.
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

// Users returns a migration that creates the users collection and indexes.
func Users(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     1,
		Description: "create users collection and indexes",
		Up: func(ctx context.Context) error {
			coll := session.Collection("users")

			indexes := []mongo.IndexModel{
				{
					Keys:    bson.D{{Key: "email", Value: 1}},
					Options: options.Index().SetUnique(true),
				},
				{
					Keys: bson.D{
						{Key: "authProviders.type", Value: 1},
						{Key: "authProviders.externalID", Value: 1},
					},
					Options: options.Index().SetUnique(true).SetSparse(true),
				},
			}

			_, err := mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create user indexes: %w", err)
			}
			return nil
		},
	}
}
