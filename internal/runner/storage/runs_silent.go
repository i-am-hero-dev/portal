package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// silentSince holds only while the turn gave no sign of life since it was seen: also none
// that the hub took and did not publish yet.
func silentSince(seen *model.Run, now time.Time) bson.M {
	still := bson.M{
		fieldTakenAt: seen.Orchestrator.Tick.TakenAt, model.LeasedAtField: seen.LeasedAt, model.ActedAtField: seen.Hosted.ActedAt,
		fieldState: model.RunRunning, model.RunningAtField: seen.RunningAt,
		// A slot that a crash left full must not keep a silent run alive: an old one says
		// nothing about the last minutes. The id has whole seconds.
		"$nor": bson.A{bson.M{
			"pendingEvents._id":         bson.M{"$gt": bson.NewObjectIDFromTimestamp(now.Add(-model.OrchestratorSilence - time.Second))},
			"pendingEvents.events.kind": bson.M{"$in": model.SignsOfLife()},
		}},
	}
	if seen.Limit == nil {
		still[model.LimitField] = nil
	} else {
		still[model.LimitField+".at"], still[model.LimitEndedAtField] = seen.Limit.At, seen.Limit.EndedAt
	}
	return still
}

// CloseOverdue implements runner.RunStorage. A turn that ended well, a run that is over and
// the Stop of a person that came since stay as they are.
func (s *RunStorage) CloseOverdue(ctx context.Context, seen *model.Run, reason string, now time.Time) (bool, error) {
	res, err := s.coll.UpdateOne(ctx, bson.M{
		"_id": seen.ID, "tenantID": seen.TenantID, "live": true, fieldState: seen.State, "exitCode": seen.ExitCode,
		model.OverdueAtField: seen.Orchestrator.OverdueAt, model.TimedOutField: truthy(seen.Orchestrator.TimedOut),
	}, bson.M{"$set": withLive(bson.D{{Key: fieldState, Value: model.RunFailed}, {Key: "reason", Value: reason}, {Key: "updatedAt", Value: now}})})
	if err != nil {
		return false, fmt.Errorf("close overdue run: %w", err)
	}
	return res.MatchedCount == 1, nil
}
