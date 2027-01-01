package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// reopen opens the stored episode of the same silence again when it was closed only
// because its machine looked gone. It is one update, so of two sweeps one opens it. The
// time it was found stays, and reopenedAt is st.DetectedAt: another run of the orchestrator
// may have finished while the episode was closed, so only the first time would hide it.
func (s *StallStorage) reopen(ctx context.Context, st *model.Stall) (bool, error) {
	res, err := s.stalls.UpdateOne(ctx, bson.D{
		{Key: "tenantID", Value: st.TenantID}, {Key: fieldSessionID, Value: st.SessionID}, {Key: "lastEventAt", Value: st.LastEventAt}, {Key: fieldTaskID, Value: st.TaskID},
		{Key: fieldClosedAt, Value: bson.D{{Key: opExists, Value: true}}}, {Key: "closedWhy", Value: model.StallMachineGone},
	}, bson.D{{Key: "$set", Value: bson.D{{Key: "reopenedAt", Value: st.DetectedAt}}}, {Key: opUnset, Value: bson.D{{Key: fieldClosedAt, Value: ""}, {Key: "closedWhy", Value: ""}}}})
	if err != nil {
		return false, fmt.Errorf("open an agent stall again: %w", err)
	}
	return res.ModifiedCount == 1, nil
}
