package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
)

// limitSince holds when the limit of each notice was set.
const limitSince = "limitSince."

// MarkTold implements orchestrator.Store.
func (s *Mongo) MarkTold(ctx context.Context, projectID bson.ObjectID, n model.Notice, day string, since time.Time) error {
	set := bson.E{Key: limitSince + string(n)} // null matches a missing one
	if !since.IsZero() {
		set.Value = since
	}
	later := bson.E{Key: string(n), Value: bson.D{{Key: "$not", Value: bson.D{{Key: opGte, Value: day}}}}}
	if _, err := s.settings.UpdateOne(ctx, ofProject(ctx, projectID, set, later), bson.D{{Key: opSet, Value: bson.D{{Key: string(n), Value: day}}}}); err != nil {
		return fmt.Errorf("mark the orchestrator notice: %w", err)
	}
	return nil
}

// CloseDay implements orchestrator.Store.
func (s *Mongo) CloseDay(ctx context.Context, projectID bson.ObjectID, day string) error {
	if _, err := s.settings.UpdateOne(ctx, ofProject(ctx, projectID), bson.D{{Key: "$max", Value: bson.D{{Key: "closedDay", Value: day}}}}); err != nil {
		return fmt.Errorf("close the budget day: %w", err)
	}
	return nil
}
