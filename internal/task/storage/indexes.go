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
		// One task per security finding of a project, a deleted one included: see FindBySecFinding.
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: fieldSecFinding, Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.D{{Key: fieldSecFinding, Value: bson.D{{Key: "$exists", Value: true}}}}),
		},
		// Unique key per tenant (only for non-deleted tasks).
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "key", Value: 1}},
			Options: options.Index().
				SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
		},
		// Keep deletedAt out of the order prefix. A null predicate covers both
		// missing and null values and otherwise requires a blocking sort.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: numberField, Value: -1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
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
		// A fixed status leaves project and number in index order.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1}, {Key: "status", Value: 1}, {Key: "projectID", Value: 1}, {Key: numberField, Value: -1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
		},
		// "Tasks sharing this link": equality on the normalised link key.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "links.key", Value: 1}},
		},
		// A run's assign_task looks up the silent ends of sessions, of closed tasks too.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "refusals.sessionID", Value: 1}},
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
	if _, err := mg.EnsureIndexes(ctx, s.coll, waitingIndexes()); err != nil {
		return fmt.Errorf("ensure indexes of waiting tasks: %w", err)
	}
	if err := s.ensureWorkIndexes(ctx); err != nil {
		return err
	}
	if err := s.ensureSearchIndexes(ctx); err != nil {
		return err
	}
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{findingIndex(), filedPointsIndex()}); err != nil {
		return fmt.Errorf("ensure the indexes of findings: %w", err)
	}
	if err := s.ensureFindings(ctx); err != nil {
		return err
	}
	return s.EnsureGTDIndexes(ctx)
}
