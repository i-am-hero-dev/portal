package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TakeOverPrediction hands the task's started-run mark from oldGen to newGen,
// atomically and only while nothing newer has happened: the mark is still
// oldGen (or newGen already, so a repeat after a crash goes through, or it
// was never set) and no run newer than newGen has written a prediction. It is how the settling of an old proposal gets a generation of
// its own to write under without cutting off a prediction that started after
// the proposal, which MarkPredictionStarted with a fresh generation would do.
// False means a newer prediction exists and nothing was changed.
func (s *MongoStorage) TakeOverPrediction(ctx context.Context, taskID bson.ObjectID, oldGen, newGen string) (bool, error) {
	if oldGen == "" || newGen == "" || newGen <= oldGen {
		return false, fmt.Errorf("take over prediction: gens must be set and newGen after oldGen")
	}
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "$and", Value: bson.A{
			bson.D{{Key: "$or", Value: bson.A{
				bson.D{{Key: fieldStartedGen, Value: nil}},
				bson.D{{Key: fieldStartedGen, Value: oldGen}},
				bson.D{{Key: fieldStartedGen, Value: newGen}},
			}}},
			bson.D{{Key: "$or", Value: bson.A{
				bson.D{{Key: "tier.predictedGen", Value: nil}},
				bson.D{{Key: "tier.predictedGen", Value: bson.D{{Key: "$lte", Value: newGen}}}},
			}}},
		}},
	})
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldStartedGen, Value: newGen}}}})
	if err != nil {
		return false, fmt.Errorf("take over prediction: %w", err)
	}
	return res.MatchedCount > 0, nil
}
