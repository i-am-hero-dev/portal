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

// Subscriptions returns a migration that creates indexes for the subscriptions collection.
func Subscriptions(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     4,
		Description: "create subscriptions collection indexes",
		Up: func(ctx context.Context) error {
			coll := session.Collection("subscriptions")

			indexes := []mongo.IndexModel{
				{
					Keys:    bson.D{{Key: "tenantID", Value: 1}},
					Options: options.Index().SetUnique(true),
				},
			}

			_, err := mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create subscription indexes: %w", err)
			}
			return nil
		},
	}
}
