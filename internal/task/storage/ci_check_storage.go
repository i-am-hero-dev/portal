package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// UpsertCICheck stores one @ci scenario's check run (HERO-144): it replaces
// the scenario's entry when the stored one is for another check name or is
// older than this run, else appends it.
// Each step is one atomic update, so two check runs of the same task arriving
// together cannot drop each other's entry the way a read-modify-write of the
// whole list could. A run not newer than the stored one changes nothing.
func (s *MongoStorage) UpsertCICheck(ctx context.Context, taskID bson.ObjectID, c model.CICheck) error { //nolint:gocritic // matches the ciStore interface; AppID (HERO-263) made it larger
	base := bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}
	// 1. Replace the entry when it is for another check name (the scenario's
	// `check:` line was edited: the stale entry must go) or is older than this
	// run. "Older" mirrors model.ciNewer: by commit time when both runs carry
	// one and they differ (a slow run of an old commit must not overwrite a
	// newer commit's result), else by completion time; an equal time is a
	// redelivery of the same run and is skipped.
	byCompletion := bson.D{{Key: "at", Value: bson.D{{Key: "$lt", Value: c.At}}}}
	older := bson.A{bson.D{{Key: "name", Value: bson.D{{Key: "$ne", Value: c.Name}}}}}
	if c.CommitUnix == 0 {
		older = append(older, byCompletion)
	} else {
		older = append(older,
			// stored entry has no commit time (omitempty drops a zero one),
			// or the same commit: completion time decides
			bson.D{{Key: "at", Value: bson.D{{Key: "$lt", Value: c.At}}}, {Key: "$or", Value: bson.A{
				bson.D{{Key: "commitUnix", Value: bson.D{{Key: "$exists", Value: false}}}},
				bson.D{{Key: "commitUnix", Value: c.CommitUnix}},
			}}},
			// stored entry is of an older commit: this run wins whatever the
			// completion times say
			bson.D{{Key: "commitUnix", Value: bson.D{{Key: "$lt", Value: c.CommitUnix}}}},
		)
	}
	replace := append(bson.D{}, base...)
	replace = append(replace, bson.E{Key: "ciChecks", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "scenarioID", Value: c.ScenarioID}, {Key: "$or", Value: older},
	}}}})
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, replace), bson.D{{Key: "$set", Value: bson.D{{Key: "ciChecks.$[e]", Value: c}}}},
		options.UpdateOne().SetArrayFilters([]any{bson.D{{Key: "e.scenarioID", Value: c.ScenarioID}}}))
	if err != nil {
		return fmt.Errorf("replace ci check: %w", err)
	}
	if res.MatchedCount > 0 {
		return nil
	}
	// 2. No entry for the scenario yet: append (the filter makes a second
	// writer that got there first a no-op instead of a duplicate).
	push := append(bson.D{}, base...)
	push = append(push, bson.E{Key: "ciChecks.scenarioID", Value: bson.D{{Key: "$ne", Value: c.ScenarioID}}})
	res, err = s.coll.UpdateOne(ctx, scoped(ctx, push), bson.D{{Key: "$push", Value: bson.D{{Key: "ciChecks", Value: c}}}})
	if err != nil {
		return fmt.Errorf("add ci check: %w", err)
	}
	if res.MatchedCount == 0 {
		// Either the task is gone, or the scenario has a newer entry. Tell
		// them apart so a deleted task is not silently accepted.
		n, cerr := s.coll.CountDocuments(ctx, scoped(ctx, base))
		if cerr != nil {
			return fmt.Errorf("check task of ci check: %w", cerr)
		}
		if n == 0 {
			return errx.NotFound("task not found")
		}
	}
	return nil
}
