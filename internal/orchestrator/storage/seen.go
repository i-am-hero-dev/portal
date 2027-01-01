package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
)

// goneAfter: a session that no message reaches and that told nothing for this long is
// gone. One of the two alone happens to a session that works.
const goneAfter = 15 * time.Minute

// gone: the session ended, is out of reach, or gets no tasks in the project.
func gone(s *eventmodel.Session, id string, sessions []string, at time.Time) bool {
	return s == nil || s.Closed || !slices.Contains(sessions, id) || !s.HasLiveChannel(at) && at.Sub(s.LastEventAt) >= goneAfter
}

// Seen implements orchestrator.Events.
func (e *Events) Seen(ctx context.Context, a *taskmodel.Assignment, sessions []string, at time.Time) (bool, error) {
	rows, err := e.sessionsOf(ctx, []string{a.SessionID})
	if err != nil {
		return false, err
	}
	seen, err := e.known(ctx, []taskmodel.Task{{Assignment: a}}, rows, sessions, at)
	return seen[a.ID], err
}

// known are the assignments of the tasks whose session has the message and is not gone.
func (e *Events) known(ctx context.Context, tasks []taskmodel.Task, rows map[string]*eventmodel.Session, sessions []string, at time.Time) (map[bson.ObjectID]bool, error) {
	out := map[bson.ObjectID]bool{}
	of := map[bson.ObjectID]bson.ObjectID{} // the assignment by its message
	ids := bson.A{}
	for i := range tasks {
		a := tasks[i].Assignment
		s := rows[a.SessionID]
		if gone(s, a.SessionID, sessions, at) {
			continue
		}
		if a.SeenAt != nil {
			out[a.ID] = true
			continue
		}
		// Seen before the assignment itself kept it: only the message says so.
		if id, err := bson.ObjectIDFromHex(a.MessageID); err == nil {
			of[id] = a.ID
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	read, err := find[agentmsg.Message](ctx, e.messages, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "seenAt", Value: bson.D{{Key: "$ne", Value: nil}}}}, fieldID)
	for i := range read {
		out[of[read[i].ID]] = true
	}
	return out, err
}

// withoutKept leaves out the tasks that stay where they are: their session has seen
// the assignment, or they came back from a review and still wait for their author.
func (e *Events) withoutKept(ctx context.Context, tasks []taskmodel.Task, rows map[string]*eventmodel.Session, sessions []string, at time.Time) ([]taskmodel.Task, error) {
	if len(tasks) == 0 {
		return nil, nil
	}
	seen, err := e.known(ctx, tasks, rows, sessions, at)
	if err != nil {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	backs, err := e.Backs(ctx, ids, sessions, at)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tasks, func(t taskmodel.Task) bool {
		b := backs[t.ID]
		return seen[t.Assignment.ID] || b.AuthorFirst() && b.SessionID == t.Assignment.SessionID
	}), nil
}
