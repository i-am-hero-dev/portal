// Package storage — tier_storage.go writes the task tier values.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// ApplyTier writes one tier change and its history entry in a single update,
// so the value and its record can never disagree. Only the field of ch.Kind
// is touched, so a concurrent change of another kind is not overwritten (the
// general Update never writes "tier" either). For KindActual, actual is the
// new value; for the other kinds the value is ch.Names (empty clears it).
func (s *MongoStorage) ApplyTier(ctx context.Context, taskID bson.ObjectID, ch *tasktier.Change, actual *tasktier.Actual) error {
	_, err := s.writeTier(ctx, bson.D{}, taskID, ch, actual)
	return err
}

// ApplyActualOnce writes the actual of hand-over gen only while the stored
// actual is still the pending one of that gen (one atomic conditional update),
// so a retried or superseded read changes nothing.
func (s *MongoStorage) ApplyActualOnce(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change, actual *tasktier.Actual) (bool, error) {
	if gen == "" || ch.Kind != tasktier.KindActual {
		return false, fmt.Errorf("apply actual once: a gen and an actual change are required")
	}
	actual.Gen = gen
	return s.writeTier(ctx, bson.D{
		{Key: "tier.actual.gen", Value: gen}, {Key: "tier.actual.state", Value: tasktier.StatePending},
	}, taskID, ch, actual)
}

// ApplyActualFree writes an actual that belongs to no hand-over (the one an
// auto-merge judgement records before the task is handed over) and only while
// the stored actual has no generation: once a hand-over marked the task, its
// own read is the only writer of the actual, so a late judgement of a PR can
// neither replace the pending mark nor a finished read.
func (s *MongoStorage) ApplyActualFree(ctx context.Context, taskID bson.ObjectID, ch *tasktier.Change, actual *tasktier.Actual) (bool, error) {
	if ch.Kind != tasktier.KindActual {
		return false, fmt.Errorf("apply actual free: an actual change is required")
	}
	// A null filter value matches a missing field: no generation stored yet.
	return s.writeTier(ctx, bson.D{{Key: "tier.actual.gen", Value: nil}}, taskID, ch, actual)
}

// writeTier is the shared update; guard adds conditions to the filter. It
// reports whether the update matched.
func (s *MongoStorage) writeTier(ctx context.Context, guard bson.D, taskID bson.ObjectID, ch *tasktier.Change, actual *tasktier.Actual) (bool, error) {
	// updatedAt is left alone: a tier change must not look like an edit.
	// No $slice: the history is never rewritten, and tier changes are rare
	// (a few per task), so the array stays small without a cap.
	update := bson.D{{Key: opPush, Value: bson.D{{Key: "tier.history", Value: bson.D{
		{Key: opEach, Value: bson.A{ch}},
	}}}}}
	field := "tier." + ch.Kind
	switch {
	case ch.Kind == tasktier.KindActual:
		if actual == nil {
			return false, fmt.Errorf("apply tier: actual value missing")
		}
		update = append(update, bson.E{Key: "$set", Value: bson.D{{Key: field, Value: actual}}})
	case len(ch.Names) > 0:
		update = append(update, bson.E{Key: "$set", Value: bson.D{{Key: field, Value: ch.Names[0]}}})
	default:
		update = append(update, bson.E{Key: "$unset", Value: bson.D{{Key: field, Value: ""}}})
	}
	filter := append(bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}, guard...)
	// A tier write is reached from Temporal activities, which have no HTTP
	// session: without a tenant this refuses with an error and does not query
	// (scoped would panic and crash the worker).
	scopedFilter, err := scopedChecked(ctx, filter)
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, scopedFilter, update)
	if err != nil {
		return false, fmt.Errorf("apply tier: %w", err)
	}
	if res.MatchedCount == 0 {
		// Not matched: either no such task (an error) or the guard said no.
		if _, err := s.FindByID(ctx, taskID); err != nil {
			return false, err
		}
	}
	return res.MatchedCount > 0, nil
}
