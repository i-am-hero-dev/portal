package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// maxCalibrationTasks bounds the read: a personal tracker with more judged
// tasks than this shows the newest ones.
const maxCalibrationTasks = 5000

// verdictsPartial matches tasks that have at least one current verdict, and
// historyPartial tasks with archived ones (a re-report moves verdicts there,
// HERO-142). A partial index cannot hold an $or, so each has its own index and
// the query is the $or of both.
var (
	verdictsPartial = bson.D{{Key: "verdicts.0", Value: bson.D{{Key: "$exists", Value: true}}}}
	historyPartial  = bson.D{{Key: "verdictHistory.0", Value: bson.D{{Key: "$exists", Value: true}}}}
)

// ensureCalibrationIndexes creates the index of FindWithVerdicts: only tasks
// that carry verdicts are in it, so it stays tiny.
func (s *MongoStorage) ensureCalibrationIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "updatedAt", Value: -1}},
		Options: options.Index().SetName("tenant_verdicts").SetPartialFilterExpression(verdictsPartial),
	}, {
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "updatedAt", Value: -1}},
		Options: options.Index().SetName("tenant_verdict_history").SetPartialFilterExpression(historyPartial),
	}})
	if err != nil {
		return fmt.Errorf("ensure calibration indexes: %w", err)
	}
	return nil
}

// FindWithVerdicts returns the tenant's live tasks that have verdicts, current
// or archived (HERO-143), with only those loaded: the calibration counts need
// nothing else.
func (s *MongoStorage) FindWithVerdicts(ctx context.Context) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{bson.D{verdictsPartial[0]}, bson.D{historyPartial[0]}}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().
		SetProjection(bson.D{{Key: "verdicts", Value: 1}, {Key: "verdictHistory", Value: 1}}).
		SetSort(bson.D{{Key: "updatedAt", Value: -1}}).
		SetLimit(maxCalibrationTasks))
	if err != nil {
		return nil, fmt.Errorf("find tasks with verdicts: %w", err)
	}
	out := make([]*model.Task, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks with verdicts: %w", err)
	}
	return out, nil
}
