package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// addRounds sets Rounds of the backs among the events. taskOf has the task of
// each event by its key.
func (e *Events) addRounds(ctx context.Context, events []model.Event, taskOf map[string]bson.ObjectID) error {
	var ids []bson.ObjectID
	for i := range events {
		if ev := &events[i]; ev.Kind == model.EventVerdict && ev.Detail == taskmodel.ReviewBack {
			ids = append(ids, taskOf[ev.TaskKey])
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil},
		{Key: "mergedFrom", Value: bson.D{{Key: opIn, Value: bson.A{nil, ""}}}}, {Key: fieldReview, Value: bson.D{{Key: "$ne", Value: nil}}},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), fieldTask, fieldCreated, "review.verdict", "review.late", "review.sha", "review.reviewerUnknown", "review.points")
	if err != nil {
		return err
	}
	for i := range events {
		ev := &events[i]
		if ev.Kind != model.EventVerdict || ev.Detail != taskmodel.ReviewBack {
			continue
		}
		var until []*taskmodel.Review
		for j := range rows {
			if c := &rows[j]; c.TaskID == taskOf[ev.TaskKey] && !c.CreatedAt.After(ev.At) {
				until = append(until, c.Review)
			}
		}
		ev.Rounds = taskmodel.NewPointRounds(until)
	}
	return nil
}
