package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// freeWithin: a session counts as just freed when its turn ended this soon
// after it gave its task back.
const freeWithin = 30 * time.Minute

const fieldOpened = "openedAt" // of a session, see eventmodel.Session

// ofSessions: open sessions it may use that became free or were closed, also one
// that was just opened and waits for its first work. The end
// of any turn of one that only reviews counts, when there is something to review.
func (e *Events) ofSessions(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	if len(q.Sessions) == 0 {
		return nil, nil
	}
	rows, err := find[eventmodel.Session](ctx, e.sessions, bson.D{
		{Key: fieldSession, Value: bson.D{{Key: opIn, Value: q.Sessions}}}, {Key: fieldTask, Value: nil},
		{Key: opOr, Value: bson.A{
			bson.D{{Key: "endedAt", Value: during(q)}},
			bson.D{{Key: fieldOpened, Value: during(q)}, {Key: "endedAt", Value: nil}},
			bson.D{{Key: fieldCreated, Value: during(q)}, {Key: fieldOpened, Value: nil}, {Key: "endedAt", Value: nil}},
		}},
	}, fieldSession, "endedAt", "closed", "lastHook", "lastTool", "begun", "mcpCallers", fieldCreated, fieldOpened)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	byID := make(map[string]*eventmodel.Session, len(rows))
	for i := range rows {
		byID[rows[i].SessionID] = &rows[i]
	}
	seats, err := e.seats(ctx, byID, q.Until)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for i := range rows {
		s := &rows[i]
		at := openedAt(s)
		if s.EndedAt != nil {
			at = *s.EndedAt
		}
		ev := model.Event{Kind: model.EventGone, At: at, SessionID: s.SessionID}
		switch {
		case s.EndedAt == nil && !s.Untouched():
			continue // it works: the end of its turn counts
		case s.Closed:
		case slices.Contains(q.Reviewers, s.SessionID):
			key, werr := e.waitsForReviewer(ctx, q, s.SessionID, at)
			if werr != nil {
				return nil, werr
			}
			if key == "" {
				continue
			}
			ev.Kind, ev.TaskKey = model.EventReviewer, key
		case seats[s.SessionID].busy:
			continue // it gave one task back and works on another
		default:
			ev.Kind = model.EventIdle
			free, ferr := e.justFreed(ctx, q, s)
			if ferr != nil {
				return nil, ferr
			}
			if !free {
				continue
			}
		}
		out = append(out, ev)
	}
	return out, nil
}

// openedAt is when the session told of itself. One that was not picked up has no
// such mark.
func openedAt(s *eventmodel.Session) time.Time {
	if s.OpenedAt != nil {
		return *s.OpenedAt
	}
	return s.CreatedAt
}

// justFreed says whether the session gave its task back, or was opened, and no
// run was told that since and at the end of a turn: later turns are somebody talking to it.
// One that was handed another task is not free.
func (e *Events) justFreed(ctx context.Context, q *orchestrator.EventQuery, s *eventmodel.Session) (bool, error) {
	if s.EndedAt == nil {
		return e.notHanded(ctx, q, s.SessionID)
	}
	since := s.EndedAt.Add(-freeWithin)
	last, err := find[eventmodel.Interval](ctx, e.intervals, bson.D{
		{Key: fieldSession, Value: s.SessionID}, {Key: "to", Value: bson.D{{Key: opGte, Value: since}}},
		noReview,
	}, "to")
	if err != nil {
		return false, err
	}
	// The end of its first turn counts however long that took. A session older
	// than its stored events cannot tell which turn this was.
	var gave time.Time
	if opened := openedAt(s); !opened.Before(s.EndedAt.Add(-eventmodel.RawRetention)) {
		gave = opened
	}
	for i := range last {
		if to := last[i].To; to != nil && to.After(gave) {
			gave = *to
		}
	}
	if gave.IsZero() {
		return false, nil
	}
	seen, err := e.any(ctx, e.hooks, bson.D{
		{Key: fieldSession, Value: s.SessionID}, {Key: "receivedAt", Value: bson.D{{Key: opGte, Value: gave}, {Key: "$lt", Value: q.Since}}},
		{Key: "hookEvent", Value: eventmodel.HookStop},
	})
	if err == nil && seen { // it may have had an assignment then, which ran out
		seen, err = e.wasTold(ctx, q.ProjectID, model.EventIdle, s.SessionID, gave)
	}
	if err != nil || seen {
		return false, err
	}
	return e.notHanded(ctx, q, s.SessionID)
}

// notHanded: no open task of any project waits for the session, as in Free.
func (e *Events) notHanded(ctx context.Context, q *orchestrator.EventQuery, sessionID string) (bool, error) {
	handed, err := e.any(ctx, e.tasks, bson.D{
		{Key: "assignment.sessionID", Value: sessionID}, {Key: "assignment.expiresAt", Value: bson.D{{Key: "$gt", Value: q.Until}}},
		{Key: "deletedAt", Value: nil}, {Key: "status", Value: bson.D{{Key: "$nin", Value: taskmodel.ClosedStatuses()}}},
	})
	return !handed, err
}

func (e *Events) any(ctx context.Context, c *mongo.Collection, filter bson.D) (bool, error) {
	n, err := c.CountDocuments(ctx, mg.MustWithTenant(ctx, filter), options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("look in %s: %w", c.Name(), err)
	}
	return n > 0, nil
}
