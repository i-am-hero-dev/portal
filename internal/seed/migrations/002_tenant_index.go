package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// TenantIndex returns a migration that adds a tenantID index to the users collection.
func TenantIndex(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     2,
		Description: "add tenantID index to users collection",
		Up: func(ctx context.Context) error {
			coll := session.Collection("users")

			indexes := []mongo.IndexModel{
				{
					Keys: bson.D{{Key: "tenantID", Value: 1}},
				},
			}

			_, err := mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create tenant index: %w", err)
			}
			return nil
		},
	}
}
