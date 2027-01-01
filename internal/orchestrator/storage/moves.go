package storage

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// Moves implements orchestrator.Events.
func (e *Events) Moves(ctx context.Context, projectID bson.ObjectID, sessions []string, at time.Time) (*orchestrator.Moves, error) {
	out := &orchestrator.Moves{}
	if len(sessions) < 2 { // one to move from, one to move to
		return out, nil
	}
	handed, err := e.handedTo(ctx, sessions, at)
	if err != nil || len(handed) == 0 {
		return out, err
	}
	rows, err := e.sessionsOf(ctx, sessions)
	if err != nil {
		return nil, err
	}
	reviews, err := e.reviewsNow(ctx, sessions, at)
	if err != nil {
		return nil, err
	}
	seats, err := e.seats(ctx, rows, at)
	if err != nil {
		return nil, err
	}
	var waits []taskmodel.Task
	for i := range handed {
		t := &handed[i]
		if !taskmodel.IsClosed(t.Status) && t.ProjectID == projectID && movable(t, at) && busyElsewhere(rows[t.Assignment.SessionID], t.ID, seats, reviews) {
			waits = append(waits, *t)
		}
	}
	if waits, err = e.withoutKept(ctx, waits, rows, sessions, at); err != nil {
		return nil, err
	}
	for i := range waits {
		out.Tasks = append(out.Tasks, orchestrator.Handed{TaskKey: waits[i].Key, SessionID: waits[i].Assignment.SessionID})
	}
	if out.Free, err = e.withoutWork(ctx, sessions, handed, rows, reviews, at); err != nil {
		return nil, err
	}
	slices.SortFunc(out.Tasks, func(a, b orchestrator.Handed) int { return strings.Compare(a.TaskKey, b.TaskKey) })
	return out, nil
}

// Free implements orchestrator.Events.
func (e *Events) Free(ctx context.Context, sessions []string, at time.Time) ([]string, error) {
	return e.FreeBut(ctx, sessions, bson.ObjectID{}, at)
}

// FreeBut implements orchestrator.WorkEvents: Free, with the assignment of the task named
// left out, so that a session can be asked again after it was given that one task.
func (e *Events) FreeBut(ctx context.Context, sessions []string, taskID bson.ObjectID, at time.Time) ([]string, error) {
	handed, err := e.handedTo(ctx, sessions, at)
	if err != nil {
		return nil, err
	}
	handed = slices.DeleteFunc(handed, func(t taskmodel.Task) bool { return t.ID == taskID }) //nolint:gocritic // a few
	rows, err := e.sessionsOf(ctx, sessions)
	if err != nil {
		return nil, err
	}
	reviews, err := e.reviewsNow(ctx, sessions, at)
	if err != nil {
		return nil, err
	}
	return e.withoutWork(ctx, sessions, handed, rows, reviews, at)
}

// handedTo returns the tasks that wait for one of the sessions, of every project.
func (e *Events) handedTo(ctx context.Context, sessions []string, at time.Time) ([]taskmodel.Task, error) {
	return find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: "deletedAt", Value: nil}, {Key: "assignment.sessionID", Value: bson.D{{Key: opIn, Value: sessions}}}, {Key: "assignment.expiresAt", Value: bson.D{{Key: "$gt", Value: at}}},
	}, "key", fieldProject, "status", "heldFrom", "statusHistory", "assignment", "claim", "questions", "prdReview")
}

// withoutWork picks the sessions that a message reaches and that have nothing
// to do: no task, or only ones that wait.
func (e *Events) withoutWork(ctx context.Context, sessions []string, handed []taskmodel.Task, rows map[string]*eventmodel.Session, reviews activeReviews, at time.Time) ([]string, error) {
	asks, err := e.asking(ctx, sessions)
	if err != nil {
		return nil, err
	}
	seats, err := e.seats(ctx, rows, at)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for i := range handed {
		if t := &handed[i]; !taskmodel.IsClosed(t.Status) {
			has[t.Assignment.SessionID] = true
		}
	}
	var out []string
	for _, id := range sessions {
		s := rows[id]
		// Without a live channel the assignment would be refused, and the task taken
		// back from the busy session would have nobody.
		if s.HasLiveChannel(at) && (s.EndedAt != nil || s.Untouched()) && !seats[id].busy && !has[id] && !asks[id] && len(reviews[id]) == 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

// movable: nobody took the task yet, and it can be handed out now. A task taken
// back that nobody may get would wait for no one.
func movable(t *taskmodel.Task, at time.Time) bool {
	switch {
	case t.Claim.ActiveAt(at), t.PRDReview.Awaiting(at), t.OwnerHolds() > 0, taskmodel.IsParked(t.Status):
		return false
	}
	return t.Status != taskmodel.StatusHold && t.Status != taskmodel.StatusReview
}

// busyElsewhere: the session works on another task, or reviews one. In the middle of
// a turn without either it may be about to claim this one.
func busyElsewhere(s *eventmodel.Session, task bson.ObjectID, seats map[string]seat, reviews activeReviews) bool {
	if s == nil || s.Closed {
		return false
	}
	_, away := reviews.elsewhere(s.SessionID, task)
	return away || (s.TaskID == nil || *s.TaskID != task) && seats[s.SessionID].busy
}

// asking are the sessions that wait for an answer of the owner.
func (e *Events) asking(ctx context.Context, sessions []string) (map[string]bool, error) {
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "questions", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: fieldSession, Value: bson.D{{Key: opIn, Value: sessions}}}, {Key: "answeredAt", Value: nil}}}}},
	}, "status", "heldFrom", "statusHistory", "questions")
	out := map[string]bool{}
	for i := range tasks {
		for j := range tasks[i].Questions {
			if q := &tasks[i].Questions[j]; q.Open() && !tasks[i].SetAside(q) && !taskmodel.IsClosed(tasks[i].Status) {
				out[q.SessionID] = true
			}
		}
	}
	return out, err
}
