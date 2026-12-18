package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// UpdateByRunner applies a runner's report to its own live run: only the
// runner that leased it can, and never after the run ended.
func (s *RunStorage) UpdateByRunner(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
	var r model.Run
	err := s.coll.FindOneAndUpdate(ctx,
		bson.D{
			{Key: "_id", Value: id},
			{Key: "tenantID", Value: tenantID},
			{Key: "runnerID", Value: runnerID},
			{Key: "live", Value: true},
		},
		bson.D{{Key: "$set", Value: withLive(set)}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update run: %w", err)
	}
	return &r, nil
}

// SetIfLive sets fields of a live run of tenantID; false when the run is
// already over (so a late deadline never overwrites "cleaned").
func (s *RunStorage) SetIfLive(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: "live", Value: true}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("set run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// RequeueIfUnconfirmed applies set only while the run is still preparing,
// unconfirmed and leased by runnerID (HERO-180 review).
func (s *RunStorage) RequeueIfUnconfirmed(ctx context.Context, tenantID string, id bson.ObjectID, runnerID *bson.ObjectID, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunPreparing}, {Key: "confirmed", Value: false}, {Key: "runnerID", Value: runnerID}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("requeue run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// SetIfQueued sets fields of a run only while it is still queued (nobody
// leased it): a cancel or a "not started" never hits a run that another
// runner took a moment ago (HERO-156 review).
func (s *RunStorage) SetIfQueued(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunQueued}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("set queued run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// Set sets fields of a run of tenantID whatever its state.
func (s *RunStorage) Set(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) error {
	if _, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}}, bson.D{{Key: "$set", Value: set}}); err != nil {
		return fmt.Errorf("set run: %w", err)
	}
	return nil
}

// fieldState is the run state field.
const fieldState = "state"

// withLive adds "live" to a $set that changes "state".
func withLive(set bson.D) bson.D {
	for _, e := range set {
		if e.Key == fieldState {
			if st, ok := e.Value.(string); ok {
				return append(set, bson.E{Key: "live", Value: model.IsLive(st)})
			}
		}
	}
	return set
}
