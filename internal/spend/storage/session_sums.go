package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/mg"
)

var _ spend.SessionHours = (*HourStorage)(nil)

// SessionSums sums the rows of each task that come from sessions, all hours
// together; the rows of runs are left out. A task without rows is missing.
func (s *HourStorage) SessionSums(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.HourSpend, error) {
	out := map[bson.ObjectID]model.HourSpend{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	cur, err := s.hours.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: mg.MustWithTenant(ctx, bson.D{
			{Key: fieldTask, Value: bson.D{{Key: "$in", Value: taskIDs}}},
			{Key: fieldSource, Value: bson.D{{Key: "$regex", Value: "^" + model.SessionSource}}},
		})}},
		{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$" + fieldTask},
			{Key: fieldTask, Value: bson.D{{Key: "$first", Value: "$" + fieldTask}}},
			{Key: "usd", Value: bson.D{{Key: "$sum", Value: "$usd"}}},
			{Key: fieldTokens, Value: bson.D{{Key: "$sum", Value: "$" + fieldTokens}}},
		}}},
	})
	if err != nil {
		return nil, fmt.Errorf("sum session spend: %w", err)
	}
	var rows []model.HourSpend
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode session spend: %w", err)
	}
	for _, r := range rows {
		out[r.TaskID] = r
	}
	return out, nil
}
