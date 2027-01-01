package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task"
)

// endClaim removes the claim that is on the task and writes on its own record in
// claimStarts how many status changes came before that. It is one update, so
// MongoDB orders it against a status change whatever the clocks say. The claim on
// the task is the last one recorded; when the last record is another's, the claim
// is from before the records and nothing is marked.
func endClaim() mongo.Pipeline {
	starts, last := "$"+fieldClaimStarts, bson.D{{Key: "$subtract", Value: bson.A{bson.D{{Key: "$size", Value: "$" + fieldClaimStarts}}, 1}}}
	changes := bson.D{{Key: "$size", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$statusHistory", bson.A{}}}}}}
	record := bson.D{{Key: "$arrayElemAt", Value: bson.A{starts, "$$i"}}}
	marked := bson.D{{Key: "$map", Value: bson.D{
		{Key: "input", Value: bson.D{{Key: "$range", Value: bson.A{0, bson.D{{Key: "$size", Value: starts}}}}}},
		{Key: "as", Value: "i"},
		{Key: "in", Value: bson.D{{Key: "$cond", Value: bson.A{
			bson.D{{Key: "$eq", Value: bson.A{"$$i", last}}},
			bson.D{{Key: "$mergeObjects", Value: bson.A{record, bson.D{{Key: "endedAfter", Value: changes}}}}},
			record,
		}}}},
	}}}
	recorded := bson.D{{Key: "$eq", Value: bson.A{bson.D{{Key: "$last", Value: starts + ".at"}}, "$" + fieldClaimedAt}}}
	return mongo.Pipeline{
		{{Key: "$set", Value: bson.D{{Key: fieldClaimStarts, Value: bson.D{{Key: "$cond", Value: bson.A{
			bson.D{{Key: "$and", Value: bson.A{bson.D{{Key: "$isArray", Value: starts}}, recorded}}}, marked, bson.D{{Key: "$ifNull", Value: bson.A{starts, "$$REMOVE"}}},
		}}}}}}},
		{{Key: opUnset, Value: claimField}},
	}
}

// unsetClaim removes the claim of the task matching f; ErrClaimNotHeld when
// the filter matched nothing though the task exists.
func (s *MongoStorage) unsetClaim(ctx context.Context, taskID bson.ObjectID, f bson.D) error {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, f), endClaim())
	if err != nil {
		return fmt.Errorf("clear claim: %w", err)
	}
	if res.MatchedCount == 0 {
		if _, err := s.FindByID(ctx, taskID); err != nil {
			return err
		}
		return task.ErrClaimNotHeld
	}
	return nil
}
