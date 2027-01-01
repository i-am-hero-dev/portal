package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// oldLiveIndex allowed one live run per task, whatever its lane. The index that
// replaced it has a name of its own, so a hub of the version before still starts.
const oldLiveIndex = "one_live_run_per_task"

// slotIndex allows one live run per slot (model.Orchestration).
const slotIndex = "one_live_run_per_slot"

const hostedIndex = "hosted_runs_by_change"

// EnsureIndexes: one live run per task and lane, and per slot (partial unique indexes), and the
// lease and listing lookups.
func (s *RunStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{
			Keys: bson.D{{Key: "taskID", Value: 1}, {Key: "lane", Value: 1}},
			Options: options.Index().SetName("one_live_run_per_task_lane").SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "live", Value: true}}),
		},
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "slot", Value: 1}},
			Options: options.Index().SetName(slotIndex).SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "live", Value: true}, {Key: "slot", Value: bson.D{{Key: opExists, Value: true}}}}),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldState, Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: append(bson.D{{Key: "tenantID", Value: 1}, {Key: fieldState, Value: 1}}, queueOrder()...)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: -1}}},
		{ // RecentHosted: few runs are hosted, and the others are long documents
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "updatedAt", Value: -1}},
			Options: options.Index().SetName(hostedIndex).
				SetPartialFilterExpression(bson.D{{Key: fieldKeeperSession, Value: true}}),
		},
		limitedRuns(),
	})
	if err != nil {
		return fmt.Errorf("ensure run indexes: %w", err)
	}
	if err = mg.DropIndex(ctx, s.coll, oldLiveIndex); err != nil {
		return err
	}
	return s.ensureCostIndexes(ctx)
}
