package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// CostChanged lists the runs written from one moment to another, both
// included, in no particular order; a zero until is "up to now". Only the
// fields Run.CostHours needs are read. Cross-tenant on purpose: the waiter sums
// spend by hour for everybody.
func (s *RunStorage) CostChanged(ctx context.Context, from, until time.Time) ([]*model.Run, error) {
	written := bson.D{{Key: "$gte", Value: from}}
	if !until.IsZero() {
		written = append(written, bson.E{Key: "$lte", Value: until})
	}
	fields := []string{
		"tenantID", "taskID", fieldCreatedAt, "updatedAt", "sessionHigh",
		"steps.name", "steps.status", "steps.startedAt", "steps.endedAt", "steps.costUSD", "steps.models",
		"hosted.costUSD", "hosted.costHours", "hosted.costAt",
	}
	proj := make(bson.D, 0, len(fields))
	for _, f := range fields {
		proj = append(proj, bson.E{Key: f, Value: 1})
	}
	cur, err := s.coll.Find(ctx, bson.D{{Key: fieldOrchestrator, Value: nil}, {Key: "$or", Value: bson.A{
		bson.D{{Key: "updatedAt", Value: written}}, bson.D{{Key: "hosted.costAt", Value: written}},
	}}}, options.Find().SetProjection(proj))
	if err != nil {
		return nil, fmt.Errorf("find changed run costs: %w", err)
	}
	var out []*model.Run
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode changed run costs: %w", err)
	}
	return out, nil
}

// ensureCostIndexes serves CostChanged, and the orchestrator's searches for the
// reviews of a day in one tenant and for those that ended without a verdict.
func (s *RunStorage) ensureCostIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "updatedAt", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "updatedAt", Value: 1}}},
		{Keys: bson.D{{Key: "hosted.costAt", Value: 1}}, Options: options.Index().SetSparse(true)},
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "hosted.costAt", Value: 1}},
			Options: options.Index().SetPartialFilterExpression(bson.D{{Key: "hosted.costAt", Value: bson.D{{Key: opExists, Value: true}}}}),
		},
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: model.NoVerdictAtField, Value: 1}},
			Options: options.Index().SetPartialFilterExpression(bson.D{{Key: model.NoVerdictAtField, Value: bson.D{{Key: opExists, Value: true}}}}),
		},
	}); err != nil {
		return fmt.Errorf("ensure run cost indexes: %w", err)
	}
	return nil
}
