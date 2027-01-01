package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// UpdateByRunner applies a runner's report to its own live run: only the
// runner that leased it can, and never after the run ended.
func (s *RunStorage) UpdateByRunner(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
	return s.updateFrom(ctx, tenantID, id, runnerID, nil, set)
}

// ReportByRunner implements runner.RunStorage.
func (s *RunStorage) ReportByRunner(ctx context.Context, seen *model.Run, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
	return s.updateFrom(ctx, seen.TenantID, seen.ID, runnerID, seen, set)
}

// updateFrom writes only while nothing moved the run since seen; nil = any. The
// state alone does not tell: a run goes from waiting to running and back.
func (s *RunStorage) updateFrom(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, seen *model.Run, set bson.D) (*model.Run, error) {
	var r model.Run
	filter := writeFence(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "tenantID", Value: tenantID},
		{Key: "runnerID", Value: runnerID},
		{Key: "live", Value: true},
	})
	if seen != nil {
		issue := bson.M{fieldKeeperIssue: seen.KeeperIssue}
		if seen.KeeperIssue == "" {
			issue = bson.M{fieldKeeperIssue: bson.M{"$in": bson.A{"", nil}}}
		}
		filter = append(filter, bson.E{Key: "$and", Value: bson.A{bson.M{fieldState: seen.State}, bson.M{fieldMoves: storedEpoch(seen.Moves)}, issue}})
	}
	number := int64(0) // of the report
	for _, field := range set {
		if n, ok := field.Value.(int64); ok && field.Key == model.LastReportField {
			number = n
			filter = append(filter, bson.E{Key: field.Key, Value: bson.M{"$not": bson.M{"$gte": n}}})
		}
		if field.Key == "deliveries" {
			filter = append(filter, bson.E{Key: fieldTaskStop, Value: bson.M{"$ne": true}})
		}
		if field.Key == fieldKeeperIssue {
			filter = append(filter, bson.E{Key: fieldKeeperSession, Value: true}, bson.E{Key: fieldCancelRequested, Value: bson.M{"$ne": true}}, bson.E{Key: "$and", Value: bson.A{bson.M{fieldState: bson.M{"$in": bson.A{model.RunPreparing, model.RunRunning, model.RunWaiting}}}}})
			for _, v := range set {
				if v.Key == "sessionID" {
					filter = append(filter, v)
				}
			}
		}
	}
	update, inc := bson.D{{Key: "$set", Value: withLive(set)}}, bson.M{}
	for _, field := range set {
		if field.Key == model.KeptField {
			// The session goes to its owner: the runner's grant ends in the
			// write that records it, so nothing sent under it counts later.
			inc[fieldLeaseEpoch] = 1
		}
		if seen != nil && (field.Key == fieldState && field.Value != seen.State || field.Key == fieldKeeperIssue && field.Value != seen.KeeperIssue) {
			inc[fieldMoves] = 1
		}
	}
	if len(inc) > 0 {
		update = append(update, bson.E{Key: "$inc", Value: inc})
	}
	err := s.coll.FindOneAndUpdate(ctx, filter, update,
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		current, getErr := s.Get(ctx, tenantID, id)
		if getErr != nil {
			return nil, getErr
		}
		if current.RunnerID == nil || *current.RunnerID != runnerID {
			return nil, runner.ErrRunNotFound
		}
		if number > 0 && current.LastReport >= number {
			return nil, runner.ErrRunMoved
		}
		if fenceErr := runner.CheckLease(ctx, current); fenceErr != nil {
			return nil, fenceErr
		}
		if seen != nil && current.Live && (current.Moves != seen.Moves || current.State != seen.State || current.KeeperIssue != seen.KeeperIssue) {
			return nil, runner.ErrRunMoved
		}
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
// unconfirmed and leased by runnerID.
func (s *RunStorage) RequeueIfUnconfirmed(ctx context.Context, tenantID string, id bson.ObjectID, runnerID *bson.ObjectID, epoch int64, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunPreparing}, {Key: "confirmed", Value: false}, {Key: "runnerID", Value: runnerID}, {Key: fieldLeaseEpoch, Value: storedEpoch(epoch)}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("requeue run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// SetIfQueued sets fields of a run only while it is still queued (nobody
// leased it): a cancel or a "not started" never hits a run that another
// runner took a moment ago.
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

// fieldMoves is model.Run.Moves.
const fieldMoves = "moves"

// fieldPipeline is the pipeline of an agent run.
const fieldPipeline = "pipeline"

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

// MarkNoVerdict implements runner.RunStorage. The orchestrator reads its events by time,
// up to a moment ago: an end that waited here for a connection, stored with the time from
// before the wait, would be behind what was read. The time of the caller stays the least:
// a database whose clock is behind makes it no earlier, but a wait is then covered only as
// far as the two clocks agree within the two seconds the reader leaves for a write.
func (s *RunStorage) MarkNoVerdict(ctx context.Context, tenantID string, id bson.ObjectID, at time.Time) (bool, error) {
	set := bson.D{{Key: model.NoVerdictField, Value: true}}
	if !at.IsZero() {
		set = append(set, bson.E{Key: model.NoVerdictAtField, Value: bson.D{{Key: "$max", Value: bson.A{at, "$$NOW"}}}})
	}
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: model.NoVerdictField, Value: bson.D{{Key: "$ne", Value: true}}}},
		mongo.Pipeline{{{Key: "$set", Value: set}}})
	if err != nil {
		return false, fmt.Errorf("mark a review without a verdict: %w", err)
	}
	return res.MatchedCount == 1, nil
}
