package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// ApplyPredictedIfNewer writes the predicted tier (ch.Names, empty clears it)
// and its history entry for prediction run gen, in one conditional update:
// only while the owner has set no tier and no newer run wrote one. Run ids
// are ObjectID hex, so string order is creation order. A run that wrote
// already (a retry) reports true and writes nothing again. False means the
// write is stale: the owner decided, or a newer prediction got there first.
func (s *MongoStorage) ApplyPredictedIfNewer(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change) (bool, error) {
	return s.applyPredicted(ctx, taskID, gen, ch, bson.D{{Key: "tier.predictedGen", Value: gen}, {Key: fieldByReader, Value: false}}, gen)
}

// ApplyReadPrediction is ApplyPredictedIfNewer for the reader of a task's text: only
// while its reading is the task's reading and the task is as t has it. It marks its run
// as the newest started one itself: a refused write leaves an older run its turn.
func (s *MongoStorage) ApplyReadPrediction(ctx context.Context, t *model.Task, gen string, ch *tasktier.Change) (bool, error) {
	if t.Reading == nil {
		return false, nil
	}
	set := bson.D{{Key: "tier.predictedGen", Value: gen}, {Key: fieldStartedGen, Value: gen}, {Key: fieldByReader, Value: true}}
	return s.applyPredicted(ctx, t.ID, gen, ch, set, bson.D{{Key: "$lte", Value: gen}}, atRev(t.Rev), bson.E{Key: fieldReadingID, Value: t.Reading.ID})
}

// applyPredicted writes ch and set while the newest started run is as started says and
// only holds.
func (s *MongoStorage) applyPredicted(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change, set bson.D, started any, only ...bson.E) (bool, error) {
	if gen == "" || ch.Kind != tasktier.KindPredicted {
		return false, fmt.Errorf("apply predicted: a run gen and a predicted change are required")
	}
	update := bson.D{{Key: opPush, Value: bson.D{{Key: "tier.history", Value: bson.D{{Key: opEach, Value: bson.A{ch}}}}}}}
	if len(ch.Names) > 0 {
		set = append(set, bson.E{Key: "tier.predicted", Value: ch.Names[0]})
	} else {
		update = append(update, bson.E{Key: "$unset", Value: bson.D{{Key: "tier.predicted", Value: ""}}})
	}
	update = append(update, bson.E{Key: "$set", Value: set})
	filter, err := scopedChecked(ctx, append(only, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "tier.owner", Value: nil}, // the owner's tier is unset, never stored empty
		// Only the newest started run may write: a newer Start moved
		// startedGen on, so an older run that is still applying is refused even
		// though the newer one has not written yet. Missing = no run was
		// started through the starter (older data), nothing to compare.
		{Key: "$and", Value: bson.A{bson.D{{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldStartedGen, Value: nil}},
			bson.D{{Key: fieldStartedGen, Value: started}},
		}}}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "tier.predictedGen", Value: nil}}, // null matches a missing field
			bson.D{{Key: "tier.predictedGen", Value: bson.D{{Key: "$lt", Value: gen}}}},
		}},
	}...))
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, fmt.Errorf("apply predicted tier: %w", err)
	}
	if res.MatchedCount > 0 {
		return true, nil
	}
	t, err := s.FindByID(ctx, taskID)
	if err != nil {
		return false, err
	}
	return t.Tier != nil && t.Tier.PredictedGen == gen, nil
}

// fieldByReader says whether the predicted tier is the correction of a reader.
const fieldByReader = "tier.predictedByReader"

// fieldStartedGen is the task document's mark of the newest started prediction run.
const fieldStartedGen = "tier.startedGen"

// MarkPredictionStarted records gen as the task's newest started prediction
// run, only while no newer one is recorded. It runs before the run is stored,
// so from this moment every older run's write (ApplyPredictedIfNewer) fails,
// whatever state that run is in. A stale gen reports false and changes nothing.
func (s *MongoStorage) MarkPredictionStarted(ctx context.Context, taskID bson.ObjectID, gen string) (bool, error) {
	return s.markStarted(ctx, taskID, gen)
}

// markStarted is MarkPredictionStarted while only holds too.
func (s *MongoStorage) markStarted(ctx context.Context, taskID bson.ObjectID, gen string, only ...bson.E) (bool, error) {
	if gen == "" {
		return false, fmt.Errorf("mark prediction started: a run gen is required")
	}
	filter, err := scopedChecked(ctx, append(only, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldStartedGen, Value: nil}},
			bson.D{{Key: fieldStartedGen, Value: bson.D{{Key: "$lt", Value: gen}}}},
		}},
	}...))
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldStartedGen, Value: gen}}}})
	if err != nil {
		return false, fmt.Errorf("mark prediction started: %w", err)
	}
	return res.MatchedCount > 0, nil
}
