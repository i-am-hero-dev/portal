package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// fieldHistoryReason matches any entry of the tier history.
const fieldHistoryReason = "tier.history.reason"

// ApplySeed writes the seed of a finding's task and its generation in one update: only
// while there is no seed, no reader's prediction or correction on its way, no owner tier
// and no newer run. False means one of them is there, and nothing changed.
func (s *MongoStorage) ApplySeed(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change) (bool, error) {
	set := bson.D{{Key: "tier.predictedGen", Value: gen}, {Key: fieldStartedGen, Value: gen}, {Key: fieldByReader, Value: false}}
	// A reader's saved correction is written with the generation it was saved with: a seed
	// in between would refuse it. An ended or expired reading holds nothing back.
	correcting := bson.D{{Key: "reading.answer.tier", Value: bson.D{{Key: "$exists", Value: true}}},
		{Key: fieldReadingEnded, Value: nil}, {Key: fieldReadingExpires, Value: bson.D{{Key: "$gt", Value: ch.At}}}}
	return s.applyPredicted(ctx, taskID, gen, ch, set, bson.D{{Key: "$lte", Value: gen}},
		bson.E{Key: "$nor", Value: bson.A{correcting}},
		bson.E{Key: fieldByReader, Value: bson.D{{Key: "$ne", Value: true}}},
		bson.E{Key: fieldHistoryReason, Value: bson.D{{Key: "$ne", Value: tasktier.SeedReason}}})
}

// MarkCreationStarted is MarkPredictionStarted for the run that starts when a task is
// created. It can come after the seed, and must not replace it.
func (s *MongoStorage) MarkCreationStarted(ctx context.Context, taskID bson.ObjectID, gen string) (bool, error) {
	return s.markStarted(ctx, taskID, gen, bson.E{Key: fieldHistoryReason, Value: bson.D{{Key: "$ne", Value: tasktier.SeedReason}}})
}
