package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// UpsertCICheck stores one @ci scenario's check run: it replaces
// the scenario's entry when the stored one is for another check name or is
// older than this run, else appends it.
// Each step is one atomic update, so two check runs of the same task arriving
// together cannot drop each other's entry the way a read-modify-write of the
// whole list could. A run not newer than the stored one changes nothing.
func (s *MongoStorage) UpsertCICheck(ctx context.Context, taskID bson.ObjectID, c model.CICheck) error { //nolint:gocritic // matches the ciStore interface; AppID made it larger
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
	push := append(bson.D{}, base...)
	push = append(push, bson.E{Key: "ciChecks.scenarioID", Value: bson.D{{Key: "$ne", Value: c.ScenarioID}}})
	// Two first runs of one scenario both miss the replace; the one that pushes second
	// finds the entry of the other and goes round to the replace again, which keeps the
	// newer of the two. Each round means that another writer changed the entry.
	for range ciCheckRounds {
		res, err := s.coll.UpdateOne(ctx, scoped(ctx, replace), bson.D{{Key: "$set", Value: bson.D{{Key: "ciChecks.$[e]", Value: c}}}, nextChecks()},
			options.UpdateOne().SetArrayFilters([]any{bson.D{{Key: "e.scenarioID", Value: c.ScenarioID}}}))
		if err != nil {
			return fmt.Errorf("replace ci check: %w", err)
		}
		if res.MatchedCount > 0 {
			return nil
		}
		if beforeCIPush != nil {
			beforeCIPush()
		}
		// 2. No entry for the scenario yet: append (the filter makes a second
		// writer that got there first a no-op instead of a duplicate).
		res, err = s.coll.UpdateOne(ctx, scoped(ctx, push), bson.D{{Key: "$push", Value: bson.D{{Key: "ciChecks", Value: c}}}, nextChecks()})
		if err != nil {
			return fmt.Errorf("add ci check: %w", err)
		}
		if res.MatchedCount > 0 {
			return nil
		}
		// Either the task is gone, or the scenario has an entry now. Tell
		// them apart so a deleted task is not silently accepted.
		n, cerr := s.coll.CountDocuments(ctx, scoped(ctx, base))
		if cerr != nil {
			return fmt.Errorf("check task of ci check: %w", cerr)
		}
		if n == 0 {
			return errx.NotFound("task not found")
		}
		// The scenario has an entry now: one more replace decides whether this run is newer.
	}
	return nil
}

// ciCheckRounds bounds the replace-or-append rounds of UpsertCICheck: each extra round
// needs another writer to change the entry of the scenario in between.
const ciCheckRounds = 3

// beforeCIPush runs between the replace and the append of UpsertCICheck; tests race
// another run there.
var beforeCIPush func()
