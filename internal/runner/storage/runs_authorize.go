package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// AuthorizeExec lets the runner that holds the lease of epoch start the agent of a
// preparing run. It marks the run confirmed in the same write, so an unconfirmed requeue
// (RequeueIfUnconfirmed) can no longer hand the run to another epoch once one runner was
// allowed to execute: of the two writes, the one that comes first wins. A runner of an
// older epoch, or one whose run was requeued, cancelled, asked to stop or timed out, gets false.
func (s *RunStorage) AuthorizeExec(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, epoch int64, at time.Time) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{
			{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: "live", Value: true},
			{Key: fieldState, Value: model.RunPreparing}, {Key: "runnerID", Value: runnerID},
			{Key: fieldLeaseEpoch, Value: storedEpoch(epoch)},
			{Key: fieldCancelRequested, Value: bson.D{{Key: "$ne", Value: true}}}, // a stop asked before the start
		},
		bson.D{{Key: "$set", Value: bson.D{{Key: "confirmed", Value: true}, {Key: "execAt", Value: at}, {Key: "updatedAt", Value: at}}}})
	if err != nil {
		return false, fmt.Errorf("authorize the run: %w", err)
	}
	return res.MatchedCount == 1, nil
}
