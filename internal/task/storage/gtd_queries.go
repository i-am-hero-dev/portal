// Package storage — gtd_queries.go loads the working set for GTD views.
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// maxWorkingSet guards memory: a personal tracker with more open tasks than
// this needs a cleanup, and views stay correct for the newest ones.
const maxWorkingSet = 5000

// FindWorkingSet returns every non-deleted task of the tenant that is open,
// plus tasks completed since doneSince (for "completed" views), across all
// projects and including subtasks.
func (s *MongoStorage) FindWorkingSet(ctx context.Context, doneSince time.Time) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			// cancelled tasks are closed: they leave the working set (completedAt is nil)
			bson.D{{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{model.StatusDone, model.StatusCancelled}}}}},
			bson.D{{Key: "completedAt", Value: bson.D{{Key: "$gte", Value: doneSince}}}},
		}},
	})
	cur, err := s.coll.Find(ctx, filter, optionsWorkingSet())
	if err != nil {
		return nil, fmt.Errorf("find working set: %w", err)
	}
	out := make([]*model.Task, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode working set: %w", err)
	}
	return out, nil
}

// EnsureGTDIndexes creates the index behind FindWorkingSet.
func (s *MongoStorage) EnsureGTDIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "deletedAt", Value: 1}, {Key: "status", Value: 1}, {Key: "completedAt", Value: 1}},
	}})
	if err != nil {
		return fmt.Errorf("ensure gtd indexes: %w", err)
	}
	return nil
}

// optionsWorkingSet sorts newest first and applies the size guard.
func optionsWorkingSet() *options.FindOptionsBuilder {
	return options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(maxWorkingSet)
}
