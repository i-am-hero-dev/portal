package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/runner/model"
)

// goalFence matches a hosted Claude run that can still get another goal.
func goalFence() bson.D {
	return bson.D{
		{Key: "live", Value: true},
		{Key: "mode", Value: model.ModeAuto},
		{Key: "pipeline", Value: model.SessionPipeline},
		{Key: fieldOrchestrator, Value: nil},
		{Key: fieldTaskStop, Value: bson.M{"$ne": true}},
		{Key: fieldCancelRequested, Value: bson.M{"$ne": true}},
	}
}

// GoalRun is the live hosted Claude run of a task, nil for none.
func (s *RunStorage) GoalRun(ctx context.Context, tenantID string, task bson.ObjectID) (*model.Run, error) {
	var r model.Run
	err := s.coll.FindOne(ctx, append(bson.D{{Key: "tenantID", Value: tenantID}, {Key: "taskID", Value: task}}, goalFence()...)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // no hosted session is the usual answer
	}
	if err != nil {
		return nil, fmt.Errorf("find the session of a task: %w", err)
	}
	return &r, nil
}

// SetGoal stores the next goal version if the run still has version prev, is
// under the same lease and is not stopping.
func (s *RunStorage) SetGoal(ctx context.Context, r *model.Run, prev int64, g *model.SessionGoal) (bool, error) {
	filter := append(bson.D{
		{Key: "tenantID", Value: r.TenantID}, {Key: "_id", Value: r.ID},
		{Key: fieldLeaseEpoch, Value: storedEpoch(r.LeaseEpoch)},
		{Key: "goal.version", Value: storedEpoch(prev)},
	}, goalFence()...)
	res, err := s.coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{
		// Field by field: what became of earlier versions stays.
		"goal.version": g.Version, "goal.text": g.Text, "goal.at": g.At, "goal.epoch": g.Epoch,
	}})
	if err != nil {
		return false, fmt.Errorf("store the goal of a session: %w", err)
	}
	return res.MatchedCount == 1, nil
}
