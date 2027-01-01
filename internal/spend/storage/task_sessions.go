package storage

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/mg"
)

var _ spend.TaskSessions = (*HourStorage)(nil)

// TaskSessions reads the rows sessions made for one task, by session id.
func (s *HourStorage) TaskSessions(ctx context.Context, taskID bson.ObjectID) (map[string]model.SessionSpend, error) {
	cur, err := s.hours.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldTask, Value: taskID},
		{Key: fieldSource, Value: bson.D{{Key: "$regex", Value: "^" + model.SessionSource}}},
	}), options.Find().SetProjection(bson.D{{Key: fieldSource, Value: 1}, {Key: fieldModels, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find session spend: %w", err)
	}
	var rows []struct {
		Source          string `bson:"source"`
		model.HourSpend `bson:",inline"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode session spend: %w", err)
	}
	out := map[string]model.SessionSpend{}
	for i := range rows {
		id := strings.TrimPrefix(rows[i].Source, model.SessionSource)
		one := out[id]
		one.Models = append(one.Models, rows[i].Models...)
		one.Incomplete = one.Incomplete || len(rows[i].Models) == 0
		out[id] = one
	}
	return out, nil
}
