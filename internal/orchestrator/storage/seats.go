package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// seat is what the tasks of a session leave of it.
type seat struct {
	// busy: it works on one of them.
	busy bool
	// rests is since when all of them wait, zero without one.
	rests time.Time
}

// seats reads the task that each session is bound to and the others it holds a claim on.
func (e *Events) seats(ctx context.Context, rows map[string]*eventmodel.Session, at time.Time) (map[string]seat, error) {
	out := make(map[string]seat, len(rows))
	bound := []bson.ObjectID{} // not nil: $in takes a list
	for _, s := range rows {
		if s.TaskID != nil {
			bound = append(bound, *s.TaskID)
		}
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "deletedAt", Value: nil}, {Key: opOr, Value: bson.A{
		bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: bound}}}},
		bson.D{{Key: "claim.actorID", Value: bson.D{{Key: "$gt", Value: ""}}}, {Key: "claim.expiresAt", Value: bson.D{{Key: "$gt", Value: at}}}},
	}}}, "status", "heldFrom", "statusHistory", "heldLog", "claim")
	if err != nil {
		return nil, err
	}
	for id, s := range rows {
		st := seat{busy: s.TaskID != nil} // also when that task is gone
		for i := range tasks {
			t := &tasks[i]
			isBound := s.TaskID != nil && *s.TaskID == t.ID
			if !isBound && (!t.Claim.ActiveAt(at) || !s.Holds(t.Claim.ActorID)) {
				continue
			}
			if taskmodel.IsClosed(t.Status) || taskmodel.IsParked(t.Status) {
				if isBound {
					st.busy = false // its claim can outlive it
				}
				continue
			}
			since, rests := restsSince(t, at)
			if w := t.Claim; w != nil && w.Waits != nil && (w.ActiveAt(at) || s.Holds(w.ActorID)) {
				since, rests = w.Waits.At, true // also when its claim ran out: it did not go on
			}
			if !rests {
				st.busy = true
				break
			}
			if isBound {
				st.busy = false
			}
			if since.After(st.rests) {
				st.rests = since
			}
		}
		out[id] = st
	}
	return out, nil
}

// restsSince: the task waits for something, on hold or in review, and nobody works on it
// meanwhile. One that was claimed after that is worked on: there was a way around. From
// review to hold and back it goes on waiting, so since is the first of them.
func restsSince(t *taskmodel.Task, at time.Time) (since time.Time, rests bool) {
	if t.Status != taskmodel.StatusHold && t.Status != taskmodel.StatusReview {
		return since, false
	}
	var held time.Time
	if t.Status == taskmodel.StatusHold {
		for i := range t.HeldLog {
			if h := &t.HeldLog[i]; h.Lifted || h.Ended {
				held = time.Time{}
			} else if held.IsZero() {
				held = h.At
			}
		}
	}
	since = held
	if n := len(t.StatusHistory); n > 0 && t.WorkStatus() == taskmodel.StatusReview {
		since = t.StatusHistory[n-1].ChangedAt
	}
	switch {
	case !t.Claim.ActiveAt(at) || since.IsZero() || !t.Claim.ClaimedAt.After(since):
		return since, true
	case !held.IsZero() && !t.Claim.ClaimedAt.After(held): // claimed in review, and then it went on hold
		return held, true
	}
	return since, false
}

// ofResting: sessions for tasks that hold tasks and can take another one, because
// all they have went to wait. The later of the two, the wait and the end of the turn, is
// when they became free. Each such wait is told once: a turn that ended while the session
// could take nothing told nobody.
func (e *Events) ofResting(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	if len(q.Sessions) == 0 {
		return nil, nil
	}
	rows, err := e.sessionsOf(ctx, q.Sessions)
	if err != nil {
		return nil, err
	}
	for id, s := range rows {
		// One out of reach may be dead: it would be told as free, and refused the task.
		if s.EndedAt == nil || !s.HasLiveChannel(q.Until) || slices.Contains(q.Reviewers, id) {
			delete(rows, id)
		}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	seats, err := e.seats(ctx, rows, q.Until)
	if err != nil {
		return nil, err
	}
	asks, err := e.asking(ctx, q.Sessions)
	if err != nil {
		return nil, err
	}
	reviews, err := e.reviewsNow(ctx, q.Sessions, q.Until)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for id, s := range rows {
		st, freed := seats[id], *s.EndedAt
		if st.rests.After(freed) {
			freed = st.rests
		}
		if st.busy || st.rests.IsZero() || asks[id] || len(reviews[id]) > 0 || !inside(q, freed) {
			continue
		}
		told, err := e.wasTold(ctx, q.ProjectID, model.EventIdle, id, st.rests)
		if err != nil {
			return nil, err
		}
		if told {
			continue
		}
		free, err := e.notHanded(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if free {
			out = append(out, model.Event{Kind: model.EventIdle, At: freed, SessionID: id})
		}
	}
	return out, nil
}
