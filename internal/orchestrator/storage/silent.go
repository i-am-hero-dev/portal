package storage

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// arrival is what is known of the message of an assignment.
type arrival struct{ delivered, seen *time.Time }

// arrivals reads it by assignment. A message that was seen has arrived, also without a
// delivery of record.
func (e *Events) arrivals(ctx context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]arrival, error) {
	out := map[bson.ObjectID]arrival{}
	of := map[bson.ObjectID]bson.ObjectID{} // the assignment by its message
	ids := bson.A{}
	for _, t := range tasks {
		a := t.Assignment
		out[a.ID] = arrival{delivered: a.SeenAt, seen: a.SeenAt}
		if id, err := bson.ObjectIDFromHex(a.MessageID); err == nil {
			of[id] = a.ID
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := find[agentmsg.Message](ctx, e.messages, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}}, fieldID, "deliveredAt", "seenAt")
	for i := range rows {
		m, id := &rows[i], of[rows[i].ID]
		got := out[id]
		if m.SeenAt != nil && got.seen == nil {
			got.seen = m.SeenAt
		}
		if m.DeliveredAt != nil {
			got.delivered = m.DeliveredAt
		} else if got.delivered == nil {
			got.delivered = got.seen
		}
		out[id] = got
	}
	return out, err
}

// activeAt is the last thing the session did. An idle Codex or Pi session reports the end
// of its turn again every minute: only the first of those counts.
func activeAt(s *eventmodel.Session) time.Time {
	if at := s.RestingSince(); at != nil {
		return *at
	}
	return s.LastEventAt
}

// quietSince is since when the session showed nothing while the task was its to take.
func quietSince(t *taskmodel.Task, s *eventmodel.Session, m arrival, free time.Time) time.Time {
	at := restedSince(t, s, time.Time{}, free)
	for _, when := range []time.Time{activeAt(s), *m.delivered} {
		if when.After(at) {
			at = when
		}
	}
	return at
}

// Silent implements orchestrator.Declines. It reads the sessions once and their silent
// ends once, however many are asked about.
func (e *Events) Silent(ctx context.Context, sessionIDs []string, at time.Time) (map[string]*orchestrator.Silence, error) {
	rows, err := e.sessionsOf(ctx, sessionIDs)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids, since := bson.A{}, at
	for id, s := range rows {
		ids = append(ids, id)
		if active := activeAt(s); active.Before(since) {
			since = active
		}
	}
	// Of any project and any task, closed ones too.
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "refusals", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "sessionID", Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "silent", Value: true}, {Key: "at", Value: bson.D{{Key: "$gte", Value: since}}},
	}}}}}, "key", "refusals")
	if err != nil {
		return nil, err
	}
	out := map[string]*orchestrator.Silence{}
	for id, s := range rows {
		if found := silenceOf(id, s, tasks, at); found != nil {
			out[id] = found
		}
	}
	return out, nil
}

// silenceOf judges one session by the silent ends of all the asked ones.
func silenceOf(sessionID string, s *eventmodel.Session, tasks []taskmodel.Task, at time.Time) *orchestrator.Silence {
	active := activeAt(s)
	var key string
	var newest time.Time
	for i := range tasks {
		for _, r := range tasks[i].Refusals {
			if r.Silent && r.SessionID == sessionID && !r.At.Before(active) && r.At.After(newest) {
				key, newest = tasks[i].Key, r.At
			}
		}
	}
	// A turn hangs only when it began: a session opened and left alone, or one that runs no
	// hooks, told of no turn.
	if key == "" && (s.EndedAt != nil || s.LastHook == "" || s.Untouched() || at.Sub(s.LastEventAt) < orchestrator.StaleTurnAfter) {
		return nil
	}
	return &orchestrator.Silence{Since: active, TaskKey: key}
}
