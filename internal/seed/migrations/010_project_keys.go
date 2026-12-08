package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// ProjectKeys backfills the `key` field on existing projects and adds a unique index.
// New projects already get a key on creation; this migration covers pre-existing data.
func ProjectKeys(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     10,
		Description: "backfill project keys and add unique index",
		Up: func(ctx context.Context) error {
			coll := session.Collection("projects")

			if backfillErr := backfillProjectKeys(ctx, coll); backfillErr != nil {
				return backfillErr
			}

			// Add unique index on (tenantID, key) for active projects.
			indexes := []mongo.IndexModel{
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "key", Value: 1},
					},
					Options: options.Index().
						SetUnique(true).
						SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
				},
			}

			_, err := mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create project key index: %w", err)
			}
			return nil
		},
	}
}

func backfillProjectKeys(ctx context.Context, coll *mongo.Collection) error {
	cursor, err := coll.Find(ctx, bson.D{
		{Key: "key", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}},
		{Key: "deletedAt", Value: nil},
	})
	if err != nil {
		return fmt.Errorf("find projects without key: %w", err)
	}
	defer cursor.Close(ctx)

	// Track assigned keys per tenant to avoid duplicates within a tenant.
	usedKeys := make(map[string]map[string]bool) // tenantID -> set of keys

	for cursor.Next(ctx) {
		var p struct {
			ID       bson.ObjectID `bson:"_id"`
			TenantID string        `bson:"tenantID"`
			Name     string        `bson:"name"`
		}
		if decErr := cursor.Decode(&p); decErr != nil {
			return fmt.Errorf("decode project: %w", decErr)
		}

		if usedKeys[p.TenantID] == nil {
			usedKeys[p.TenantID] = make(map[string]bool)
		}

		key := uniqueKey(model.GenerateKey(p.Name), usedKeys[p.TenantID])
		usedKeys[p.TenantID][key] = true

		if _, updErr := coll.UpdateByID(ctx, p.ID, bson.D{
			{Key: "$set", Value: bson.D{{Key: "key", Value: key}}},
		}); updErr != nil {
			return fmt.Errorf("update project %s key: %w", p.ID.Hex(), updErr)
		}
	}
	if curErr := cursor.Err(); curErr != nil {
		return fmt.Errorf("cursor error: %w", curErr)
	}
	return nil
}

// uniqueKey appends a numeric suffix if the base key already exists in the used set.
func uniqueKey(base string, used map[string]bool) string {
	if !used[base] {
		return base
	}
	for i := 2; i <= 100; i++ {
		candidate := fmt.Sprintf("%s%d", base, i)
		if !used[candidate] {
			return candidate
		}
	}
	return base + "X"
}
