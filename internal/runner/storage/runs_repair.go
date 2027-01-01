package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// EndRepair stores the terminal result of a conflict-repair run that never started its
// agent: refused (the grant was gone) or failed (the runner could not do it). The write is
// the decision itself, so it holds only for the current owner of the lease: the same
// tenant, runner and epoch, a live run still preparing, no cancel asked. A requeue to a
// later epoch, a cancel or a run that is over makes it match nothing, and false tells the
// caller that this lease is stale. The result is written once; a retry reads it back
// (model.Run.RepairEndedBy) instead of writing it again.
func (s *RunStorage) EndRepair(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, epoch int64, result, reason string, at time.Time) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{
			{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: "live", Value: true},
			{Key: fieldState, Value: model.RunPreparing}, {Key: "runnerID", Value: runnerID},
			{Key: fieldLeaseEpoch, Value: storedEpoch(epoch)},
			{Key: fieldPipeline, Value: model.RepairPipeline},
			{Key: "repair.result", Value: nil},
			{Key: fieldCancelRequested, Value: bson.D{{Key: "$ne", Value: true}}},
		},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: fieldState, Value: model.RunFailed}, {Key: "live", Value: false},
			{Key: "repair.result", Value: result}, {Key: "reason", Value: reason},
			{Key: "updatedAt", Value: at},
		}}})
	if err != nil {
		return false, fmt.Errorf("end the repair run: %w", err)
	}
	return res.MatchedCount == 1, nil
}
