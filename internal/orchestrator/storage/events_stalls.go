package storage

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// ofStalls: sessions that went silent on a task and still are. An episode that was opened
// again, because its machine is back, is an event at that time, unless a run that finished
// was told of it before.
func (e *Events) ofStalls(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	rows, err := find[eventmodel.Stall](ctx, e.stalls, bson.D{
		{Key: "$or", Value: bson.A{bson.D{{Key: "detectedAt", Value: during(q)}}, bson.D{{Key: "reopenedAt", Value: during(q)}}}},
		{Key: "closedAt", Value: nil}, {Key: fieldTaskKey, Value: bson.D{{Key: "$regex", Value: "^" + q.ProjectKey + "-"}}},
	}, fieldTaskKey, "sessionID", "detectedAt", "reopenedAt")
	if err != nil {
		return nil, err
	}
	out := make([]model.Event, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		at := r.DetectedAt
		if !inside(q, at) && r.ReopenedAt != nil {
			at = *r.ReopenedAt
			told, terr := e.stallTold(ctx, q.ProjectID, r)
			if terr != nil {
				return nil, terr
			}
			if told {
				continue
			}
		}
		out = append(out, model.Event{Kind: model.EventStuck, At: at, TaskKey: r.TaskKey, SessionID: r.SessionID})
	}
	return out, nil
}

// stallTold: a run that finished was told of this silence since it was found. A log from
// before the session was kept with the reason names only the task, and counts.
func (e *Events) stallTold(ctx context.Context, project bson.ObjectID, r *eventmodel.Stall) (bool, error) {
	return e.toldSince(ctx, project, r.DetectedAt, bson.D{
		{Key: "kind", Value: model.EventStuck}, {Key: fieldTaskKey, Value: r.TaskKey}, {Key: "who", Value: bson.D{{Key: opIn, Value: bson.A{r.SessionID, nil}}}},
	})
}

// toldSince: a run that looked after since had this reason in its log, and finished. One
// that was lost, or did not end its turn, told nobody.
func (e *Events) toldSince(ctx context.Context, project bson.ObjectID, since time.Time, reason bson.D) (bool, error) {
	later := bson.D{{Key: "$gt", Value: since}}
	runs, err := find[model.Run](ctx, e.own, bson.D{
		{Key: fieldProject, Value: project}, {Key: "role", Value: model.RoleOrchestrator}, {Key: "at", Value: later}, {Key: "through", Value: later},
		{Key: "log.woke", Value: bson.D{{Key: "$elemMatch", Value: reason}}},
	}, fieldRun)
	if err != nil || len(runs) == 0 {
		return false, err
	}
	ids := make([]bson.ObjectID, len(runs))
	for i := range runs {
		ids[i] = runs[i].RunID
	}
	done, err := e.Handled(ctx, ids)
	return len(done) > 0, err
}
