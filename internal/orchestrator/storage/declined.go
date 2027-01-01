package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Declined implements orchestrator.Declines.
func (e *Events) Declined(ctx context.Context, projectID bson.ObjectID, wait time.Duration, at time.Time) (now []orchestrator.Declined, next time.Time, err error) {
	tasks, err := e.handedOnly(ctx, projectID, at)
	if err != nil || len(tasks) == 0 {
		return nil, next, err
	}
	ids, sessions := make([]bson.ObjectID, len(tasks)), make([]string, len(tasks))
	for i, t := range tasks {
		ids[i], sessions[i] = t.ID, t.Assignment.SessionID
	}
	rows, err := e.sessionsOf(ctx, sessions)
	if err != nil {
		return nil, next, err
	}
	reviews, err := e.reviewsNow(ctx, sessions, at)
	if err != nil {
		return nil, next, err
	}
	seats, err := e.seats(ctx, withoutTasks(rows, ids), at)
	if err != nil {
		return nil, next, err
	}
	said, err := e.saidOn(ctx, ids)
	if err != nil {
		return nil, next, err
	}
	open, err := e.openSince(ctx, tasks)
	if err != nil {
		return nil, next, err
	}
	arrived, err := e.arrivals(ctx, tasks)
	if err != nil {
		return nil, next, err
	}
	later := func(when time.Time) {
		if next.IsZero() || when.Before(next) {
			next = when
		}
	}
	for _, t := range tasks {
		a := t.Assignment
		s := rows[a.SessionID]
		if s == nil {
			s = &eventmodel.Session{}
		}
		m := arrived[a.ID]
		// Seen and left is declined; whatever else reached the session can only be silent.
		silent := !(m.seen != nil && s.EndedAt != nil)
		switch {
		case silent && m.delivered == nil:
			later(at.Add(orchestrator.SilentAfter)) // it may arrive right after this look
			continue
		case !silent && (a.SeenAt == nil || seats[a.SessionID].busy || len(reviews[a.SessionID]) > 0):
			continue // its other work comes first: the end of that is a new look
		}
		comment, handedOver := saidSince(said[t.ID], s, a.AssignedAt)
		if handedOver {
			continue
		}
		since, blocked := open[t.ID]
		if blocked && since.IsZero() {
			continue
		}
		var due time.Time
		if silent {
			due = quietSince(t, s, m, since).Add(orchestrator.SilentAfter)
		} else {
			due = restedSince(t, s, seats[a.SessionID].rests, since).Add(wait)
		}
		if due.After(at) {
			later(due)
			continue
		}
		now = append(now, orchestrator.Declined{TaskID: t.ID, TaskKey: t.Key, SessionID: a.SessionID, Decline: taskmodel.Decline{
			Assignment: a.ID, Comment: comment, Asked: len(t.Questions), At: at, Silent: silent,
		}})
	}
	return now, next, nil
}

// handedOnly returns the tasks that wait for a session which was handed them, and for
// nothing else: neither the owner, nor a hold, a review or a date, nor a run.
func (e *Events) handedOnly(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]*taskmodel.Task, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil},
		{Key: "assignment.expiresAt", Value: bson.D{{Key: "$gt", Value: at}}},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: append(taskmodel.ClosedStatuses(), taskmodel.StatusHold, taskmodel.StatusReview)}}},
	}, append([]string{"key", "assignment", "claim", "questions", "lastStatusChangeAt", "deferUntil", "prdReview.state", "prdReview.at", "dependsOn", "blockedBy"}, waitFields...)...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids, tasks := make([]bson.ObjectID, len(rows)), make([]*taskmodel.Task, len(rows))
	for i := range rows {
		ids[i], tasks[i] = rows[i].ID, &rows[i]
	}
	waiting, err := e.backsThatWait(ctx, tasks, at)
	if err != nil {
		return nil, err
	}
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, liveOn(ids), fieldTask)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tasks, func(t *taskmodel.Task) bool {
		return t.Claim.ActiveAt(at) || waiting[t.ID] || hasOpenQuestion(t) || parked(t, at) ||
			slices.ContainsFunc(runs, func(r runnermodel.Run) bool { return r.TaskID == t.ID }) //nolint:gocritic // a few
	}), nil
}

// hasOpenQuestion: also one that is still being sorted.
func hasOpenQuestion(t *taskmodel.Task) bool {
	for i := range t.Questions {
		if q := &t.Questions[i]; q.Open() && !t.SetAside(q) {
			return true
		}
	}
	return false
}

// openSince has the tasks that depend on others: when the last of those was closed, zero
// while one is open.
func (e *Events) openSince(ctx context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]time.Time, error) {
	var ids []bson.ObjectID
	for _, t := range tasks {
		ids = slices.Concat(ids, t.DependsOn, t.BlockedBy)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil}}, "status", "statusHistory")
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]time.Time{}
	for _, t := range tasks {
		var last time.Time
		found, open := false, false
		for i := range rows {
			o := &rows[i]
			if !slices.Contains(t.DependsOn, o.ID) && !slices.Contains(t.BlockedBy, o.ID) {
				continue
			}
			if !taskmodel.IsClosed(o.Status) {
				open = true
			} else if at := o.ClosedSince(); !at.IsZero() {
				found = true
				if at.After(last) {
					last = at
				}
			}
		}
		if open {
			out[t.ID] = time.Time{}
		} else if found {
			out[t.ID] = last
		}
	}
	return out, nil
}

// withoutTasks are the sessions as if they were not bound to these tasks. A session stays
// bound to one that it had before, which says nothing about whether it takes it again.
func withoutTasks(rows map[string]*eventmodel.Session, tasks []bson.ObjectID) map[string]*eventmodel.Session {
	out := make(map[string]*eventmodel.Session, len(rows))
	for id, s := range rows {
		if s.TaskID != nil && slices.Contains(tasks, *s.TaskID) {
			free := *s
			free.TaskID = nil
			s = &free
		}
		out[id] = s
	}
	return out
}

// restedSince is since when the session could have taken the task and did nothing: it knew
// of it, its turn was over, its other work waited, what the task depends on was done, and no
// hold ended and no answer came later.
func restedSince(t *taskmodel.Task, s *eventmodel.Session, others, free time.Time) time.Time {
	at := offeredSince(t)
	later := func(when *time.Time) {
		if when != nil && when.After(at) {
			at = *when
		}
	}
	later(t.Assignment.SeenAt)
	later(s.RestingSince())
	later(&others)
	later(&free)
	later(t.DeferUntil)
	if t.PRDReview != nil {
		later(&t.PRDReview.At)
	}
	for i := range t.Questions {
		later(t.Questions[i].AnsweredAt)
		if tr := t.Questions[i].Triage; tr != nil {
			later(&tr.At) // one that came back to the session
		}
	}
	return at
}

// saidOn are the comments on the tasks, the oldest first, without their text.
func (e *Events) saidOn(ctx context.Context, tasks []bson.ObjectID) (map[bson.ObjectID][]taskmodel.Comment, error) {
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: tasks}}}, {Key: "deletedAt", Value: nil},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), fieldTask, fieldCreated, "authorID", "report.state")
	out := map[bson.ObjectID][]taskmodel.Comment{}
	for i := range rows {
		out[rows[i].TaskID] = append(out[rows[i].TaskID], rows[i])
	}
	return out, err
}

// saidSince returns the last comment of the session after a moment, and whether anybody
// handed the task over after it.
func saidSince(said []taskmodel.Comment, s *eventmodel.Session, since time.Time) (last *bson.ObjectID, handedOver bool) {
	for i := range said {
		c := &said[i]
		if c.CreatedAt.Before(since) {
			continue
		}
		if c.Report != nil && c.Report.State == taskmodel.ReportReadyForReview {
			return nil, true
		}
		if s.Holds(c.AuthorID) {
			last = &c.ID
		}
	}
	return last, false
}
