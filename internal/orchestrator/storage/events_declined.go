package storage

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ofDeclined: a session saw its assignment and did not take the task, or went silent with
// it, and it can still be given to somebody.
func (e *Events) ofDeclined(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldProject, Value: q.ProjectID}, {Key: "deletedAt", Value: nil},
		{Key: "refusals", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: opOr, Value: bson.A{bson.D{{Key: "declined", Value: true}}, bson.D{{Key: "silent", Value: true}}}}, {Key: "at", Value: during(q)}}}}},
	}, append([]string{"refusals", "claimStarts.at"}, taskFields...)...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	tasks := map[bson.ObjectID]*taskmodel.Task{}
	for i := range rows {
		t := &rows[i]
		if t.Assignment.ActiveAt(q.Until) || t.Claim.ActiveAt(q.Until) || hasOpenQuestion(t) || parked(t, q.Until) ||
			t.Status == taskmodel.StatusReview || taskmodel.IsClosed(t.Status) || taskmodel.IsParked(t.Status) {
			continue
		}
		tasks[t.ID] = t
	}
	blocked, err := e.blocked(ctx, tasks)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for id, t := range tasks {
		last := &t.Refusals[len(t.Refusals)-1]                                                                          // the newest: an older one was told, or somebody had the task since
		claimed := slices.ContainsFunc(t.ClaimStarts, func(c taskmodel.ClaimStart) bool { return c.At.After(last.At) }) //nolint:gocritic // a few
		if blocked[id] || claimed || !last.Declined && !last.Silent || !inside(q, last.At) {
			continue
		}
		ev := model.Event{Kind: model.EventDeclined, At: last.At, TaskKey: t.Key, SessionID: last.SessionID, Quiet: last.Silent}
		if last.Comment != nil {
			ev.Detail = last.Comment.Hex()
		}
		out = append(out, ev)
	}
	return out, nil
}
