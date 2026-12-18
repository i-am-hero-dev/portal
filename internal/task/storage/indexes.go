package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// EnsureIndexes creates the required indexes on the tasks and task_counters collections.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		// Unique key per tenant (only for non-deleted tasks).
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "key", Value: 1}},
			Options: options.Index().
				SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
		},
		// Project listing: filter by tenantID + projectID, exclude deleted.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		// Index for filtering by type within a project (used by Story 8-5 task filtering).
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "type", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		// Index for filtering by priority within a project (used by Story 8-5 task filtering).
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "priority", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		// Index for filtering by status within a project (Story 3.3 workflow).
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "status", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		// "Tasks sharing this link": equality on the normalised link key.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "links.key", Value: 1}},
		},
		// Subtask listing by parent (Story 3.4).
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "parentTaskID", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		// Subtask status counting for auto-complete check (Story 3.4).
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "parentTaskID", Value: 1},
				{Key: "status", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		// The daily cap of PRD reviews counts a tenant's reviews since midnight;
		// only tasks that have a review are in the index.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "prdReview.at", Value: 1}},
			Options: options.Index().
				SetPartialFilterExpression(bson.D{{Key: "prdReview.at", Value: bson.D{{Key: "$type", Value: "date"}}}}),
		},
		// The second look after a PRD change finds the tasks judged against a
		// PRD; only those are in the index.
		{
			Keys: bson.D{{Key: "prdReview.prdAt", Value: 1}},
			Options: options.Index().
				SetPartialFilterExpression(bson.D{{Key: "prdReview.prdAt", Value: bson.D{{Key: "$type", Value: "date"}}}}),
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure task indexes: %w", err)
	}

	// Counter collection needs a unique index on (tenantID, projectID) to guarantee
	// one counter document per project per tenant for atomic task numbering.
	counterIndexes := []mongo.IndexModel{
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},
	}

	_, err = mg.EnsureIndexes(ctx, s.counterColl, counterIndexes)
	if err != nil {
		return fmt.Errorf("ensure task counter indexes: %w", err)
	}
	if err := s.ensureCalibrationIndexes(ctx); err != nil {
		return err
	}
	return s.EnsureGTDIndexes(ctx)
}
