package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// presence is what the sessions bound to a task did last.
type presence struct {
	// working: one that is open did something within patience. A session keeps
	// its task when its claim ran out, so the task alone does not tell.
	working bool
	// last is the newest event of any of them, also of a closed one. For one that
	// reviews another task now it is the start of that review.
	last time.Time
}

// boundTo returns the presence on each of the tasks that a session is bound to.
func (e *Events) boundTo(ctx context.Context, taskIDs []bson.ObjectID, at time.Time) (map[bson.ObjectID]presence, error) {
	out := map[bson.ObjectID]presence{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	of := bson.E{Key: fieldTask, Value: bson.D{{Key: opIn, Value: taskIDs}}}
	open, err := find[eventmodel.Interval](ctx, e.intervals, bson.D{of, {Key: "to", Value: nil}, noReview}, fieldTask, fieldSession)
	if err != nil || len(open) == 0 {
		return out, err
	}
	ids := make([]string, len(open))
	for i := range open {
		ids[i] = open[i].SessionID
	}
	sessions, err := e.sessionsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	now, err := e.reviewsNow(ctx, ids, at)
	if err != nil {
		return nil, err
	}
	for i := range open {
		s := sessions[open[i].SessionID]
		if s == nil {
			continue
		}
		p := out[open[i].TaskID]
		last := s.LastEventAt
		if since, away := now.elsewhere(s.SessionID, open[i].TaskID); away {
			last = since // what it did after that was for the other task
		} else if !s.Closed && last.After(at.Add(-patience)) {
			p.working = true
		}
		if last.After(p.last) {
			p.last = last
		}
		out[open[i].TaskID] = p
	}
	return out, nil
}

// activeReviews are the tasks that sessions have a review of now, by session.
type activeReviews map[string][]taskmodel.Task

// elsewhere tells whether the session reviews another task than this one now, and
// since when. It may still be bound to this one: a review binds it to nothing.
func (r activeReviews) elsewhere(session string, task bson.ObjectID) (since time.Time, away bool) {
	for i := range r[session] {
		if t := &r[session][i]; t.ID != task && (!away || t.ReviewHold.StartedAt.Before(since)) {
			since, away = t.ReviewHold.StartedAt, true
		}
	}
	return since, away
}

// reviewsNow looks in every project, also at closed tasks: a session reviews for
// all of them. Only that there is such a review is used, nothing of its task is told.
func (e *Events) reviewsNow(ctx context.Context, sessions []string, at time.Time) (activeReviews, error) {
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "reviewHold.sessionID", Value: bson.D{{Key: opIn, Value: sessions}}},
		{Key: "reviewHold.expiresAt", Value: bson.D{{Key: "$gt", Value: at}}},
	}, "reviewHold.sessionID", "reviewHold.startedAt")
	out := activeReviews{}
	for i := range tasks {
		id := tasks[i].ReviewHold.SessionID
		out[id] = append(out[id], tasks[i])
	}
	return out, err
}

// lateReviewers are sessions whose review of a task ran out of time.
type lateReviewers struct {
	sessions map[string]*eventmodel.Session
	now      activeReviews
}

// reviewers returns the sessions whose review of one of the tasks ran out of time.
func (e *Events) reviewers(ctx context.Context, b *board, tasks []taskmodel.Task) (*lateReviewers, error) {
	var ids []string
	for i := range tasks {
		if r := tasks[i].ReviewHold; r != nil && r.SessionID != "" {
			ids = append(ids, r.SessionID)
		}
	}
	out := &lateReviewers{}
	if len(ids) == 0 {
		return out, nil
	}
	var err error
	if out.sessions, err = e.sessionsOf(ctx, ids); err != nil {
		return nil, err
	}
	out.now, err = e.reviewsNow(ctx, ids, b.q.At)
	return out, err
}

// stillReviews: the session whose review of t ran out of time is at it all the
// same. A reviewer claims nothing, so what counts is that it is in the middle of a
// turn, or bound to t, and neither has another task nor reviews one.
func (r *lateReviewers) stillReviews(t *taskmodel.Task, at time.Time) bool {
	if t.ReviewHold == nil {
		return false
	}
	s := r.sessions[t.ReviewHold.SessionID]
	if s == nil || s.Closed || !s.LastEventAt.After(at.Add(-patience)) {
		return false
	}
	if _, away := r.now.elsewhere(s.SessionID, t.ID); away {
		return false
	}
	if s.TaskID != nil {
		return *s.TaskID == t.ID
	}
	return s.EndedAt == nil
}

// sessionRow is a session as stored, with the mark that only the pause reads.
type sessionRow struct {
	eventmodel.Session `bson:",inline"`
	AskedForWorkAt     time.Time `bson:"askedForWorkAt"`
}

func (e *Events) sessionRows(ctx context.Context, ids []string) ([]sessionRow, error) {
	return find[sessionRow](ctx, e.sessions, bson.D{{Key: fieldSession, Value: bson.D{{Key: opIn, Value: slices.Compact(slices.Sorted(slices.Values(ids)))}}}},
		fieldSession, fieldTask, "endedAt", "restsSince", "closed", "lastEventAt", "channelSeenAt", "deliveryProblem", "lastHook", "lastTool", "begun", "mcpCallers", fieldAskedAt)
}

// sessionsOf returns the sessions with these ids.
func (e *Events) sessionsOf(ctx context.Context, ids []string) (map[string]*eventmodel.Session, error) {
	rows, err := e.sessionRows(ctx, ids)
	out := make(map[string]*eventmodel.Session, len(rows))
	for i := range rows {
		out[rows[i].SessionID] = &rows[i].Session
	}
	return out, err
}
