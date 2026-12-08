package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// StaleTaskFields creates indexes for stale task detection queries and backfills
// the denormalized lastStatusChangeAt field from the last StatusHistory entry.
func StaleTaskFields(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     23,
		Description: "add stale detection indexes and backfill lastStatusChangeAt",
		Database:    "mongodb",
		Up: func(ctx context.Context) error {
			coll := session.Collection("tasks")

			// Create indexes for stale detection queries.
			indexes := []mongo.IndexModel{
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "projectID", Value: 1},
						{Key: "staleAt", Value: 1},
					},
				},
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "projectID", Value: 1},
						{Key: "status", Value: 1},
						{Key: "lastStatusChangeAt", Value: 1},
					},
				},
			}

			if _, err := mg.EnsureIndexes(ctx, coll, indexes); err != nil {
				return fmt.Errorf("create stale detection indexes: %w", err)
			}

			// Backfill lastStatusChangeAt from the last StatusHistory entry.
			// Uses $set with $arrayElemAt to extract the changedAt of the last
			// element in statusHistory. Tasks with empty statusHistory are skipped.
			_, err := coll.UpdateMany(ctx,
				bson.D{
					{Key: "lastStatusChangeAt", Value: bson.D{{Key: "$exists", Value: false}}},
					{Key: "statusHistory", Value: bson.D{{Key: "$exists", Value: true}}},
					{Key: "statusHistory.0", Value: bson.D{{Key: "$exists", Value: true}}},
				},
				bson.A{
					bson.D{{Key: "$set", Value: bson.D{
						{Key: "lastStatusChangeAt", Value: bson.D{
							{Key: "$arrayElemAt", Value: bson.A{"$statusHistory.changedAt", -1}},
						}},
					}}},
				},
			)
			if err != nil {
				return fmt.Errorf("backfill lastStatusChangeAt: %w", err)
			}

			return nil
		},
	}
}
