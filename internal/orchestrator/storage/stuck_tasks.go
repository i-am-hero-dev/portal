package storage

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// unreviewed: tasks in review whose last commit has no ok and that nobody
// reviews, and tasks that have their ok, wait for nothing and were not closed. One on
// hold is not in review: when its commit holds the release, EventHoldsMain names it.
func (e *Events) unreviewed(ctx context.Context, b *board) ([]model.Event, error) {
	var tasks []taskmodel.Task
	for i := range b.tasks {
		if t := &b.tasks[i]; t.Status == taskmodel.StatusReview && !b.live[t.ID] && !t.ReviewHold.ActiveAt(b.q.At) {
			tasks = append(tasks, *t)
		}
	}
	var err error
	if b.pulls, b.merged, err = e.pullsOf(ctx, tasks); err != nil {
		return nil, err
	}
	if b.toDeploy, err = e.toDeploy(ctx, b); err != nil {
		return nil, err
	}
	if b.checked, err = e.leftToChecks(ctx, tasks); err != nil {
		return nil, err
	}
	bare, noCommit, reportOnly, err := e.withoutOK(ctx, tasks, onlyCommitsCount)
	if err != nil {
		return nil, err
	}
	by, err := e.reviewers(ctx, b, tasks)
	if err != nil {
		return nil, err
	}
	lost, err := e.lastLostReview(ctx, tasks)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for i := range tasks {
		t := &tasks[i]
		ev := model.Event{Kind: model.EventUnreviewed, At: handedOver(t), TaskKey: t.Key, NoCommit: noCommit[t.Key], ReportOnly: reportOnly[t.Key]}
		if r := t.ReviewHold; r != nil {
			if by.stillReviews(t, b.q.At) {
				continue
			}
			if r.ExpiresAt.After(ev.At) {
				ev.At = r.ExpiresAt
			}
		}
		if at := lost[t.ID]; bare[t.Key] && at.After(ev.At) {
			ev.At = at // news also to a run that was told of the task before that
		}
		if !bare[t.Key] {
			if waitsOn(b, t) {
				continue
			}
			ev.Kind = model.EventUnclosed
		}
		out = append(out, ev)
	}
	return out, e.lacks(ctx, b, unclosedOf(tasks, out))
}

// unclosedOf finds the events of tasks that have their ok, by task.
func unclosedOf(tasks []taskmodel.Task, events []model.Event) map[bson.ObjectID]*model.Event {
	ids := make(map[string]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[tasks[i].Key] = tasks[i].ID
	}
	out := map[bson.ObjectID]*model.Event{}
	for i := range events {
		if ev := &events[i]; ev.Kind == model.EventUnclosed {
			out[ids[ev.TaskKey]] = ev
		}
	}
	return out
}

// untaken: assignments that ran out, and those a free session did not take.
func (e *Events) untaken(ctx context.Context, b *board) ([]model.Event, error) {
	var out []model.Event
	waits := map[string]*taskmodel.Task{}
	var ids []string
	for i := range b.tasks {
		t := &b.tasks[i]
		a := t.Assignment
		switch {
		case a == nil || b.waiting[t.ID] || t.Status == taskmodel.StatusHold || t.Status == taskmodel.StatusReview || b.live[t.ID] || b.bound[t.ID].working || t.Claim.ActiveAt(b.q.At):
		case !a.ActiveAt(b.q.At):
			out = append(out, model.Event{Kind: model.EventUntaken, At: untakenSince(t), TaskKey: t.Key, SessionID: a.SessionID})
		case offeredSince(t).Before(b.q.At.Add(-patience)):
			waits[t.Key] = t
			ids = append(ids, a.SessionID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	sessions, err := e.sessionsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	seats, err := e.seats(ctx, sessions, b.q.At)
	if err != nil {
		return nil, err
	}
	for key, t := range waits {
		s := sessions[t.Assignment.SessionID]
		if s != nil && (s.Closed || !seats[s.SessionID].busy && s.EndedAt != nil && s.RestingSince().Before(b.q.At.Add(-patience))) {
			out = append(out, model.Event{Kind: model.EventUnclaimed, At: offeredSince(t), TaskKey: key, SessionID: s.SessionID})
		}
	}
	return out, nil
}

// offeredSince is when the session of the assignment could first take the task: not
// while it was on hold.
func offeredSince(t *taskmodel.Task) time.Time {
	at := t.Assignment.AssignedAt
	if c := t.LastStatusChangeAt; c != nil && c.After(at) {
		return *c
	}
	return at
}

// withNobody: tasks on the way to the goal, or of the whole project once the
// goal is closed, that nothing blocks and nobody has had for a while. A task in
// progress counts wherever it is: somebody began it, and it is lost without a holder.
func (e *Events) withNobody(ctx context.Context, b *board) ([]model.Event, error) {
	var idle []*taskmodel.Task
	var ids []bson.ObjectID
	needed := map[bson.ObjectID]bool{}
	for _, t := range b.towardsGoal() {
		needed[t.ID] = true
	}
	for i := range b.tasks {
		t := &b.tasks[i]
		if !needed[t.ID] && t.Status != taskmodel.StatusInProgress {
			continue
		}
		if b.workable(t) && !b.taken(t) && t.Assignment == nil && !asksOwner(t) {
			idle, ids = append(idle, t), append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	held, err := find[eventmodel.Interval](ctx, e.intervals, bson.D{{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, noReview}, fieldTask, fieldSession, "to")
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for _, t := range idle {
		at := aloneSince(t)
		if seen := b.bound[t.ID].last; seen.After(at) {
			at = seen
		}
		last, until := "", time.Time{}
		for i := range held {
			if to := held[i].To; held[i].TaskID == t.ID && to != nil && to.After(until) {
				last, until = held[i].SessionID, *to
			}
		}
		if until.After(at) {
			at = until
		}
		wait := patience
		if !needed[t.ID] {
			wait = offGoalPatience
		}
		if !at.After(b.q.At.Add(-wait)) {
			out = append(out, model.Event{Kind: model.EventNobody, At: at, TaskKey: t.Key, SessionID: last})
		}
	}
	return out, nil
}

// workable: somebody could work on the task itself now.
func (b *board) workable(t *taskmodel.Task) bool {
	if b.parents[t.ID] || b.blocked[t.ID] || b.waiting[t.ID] || t.Status == taskmodel.StatusHold {
		return false
	}
	return t.Status == taskmodel.StatusInProgress || waits(&orchestrator.EventQuery{Until: b.q.At}, t)
}

// aloneSince is when the task last changed hands, as far as the task tells.
func aloneSince(t *taskmodel.Task) time.Time {
	at := t.CreatedAt
	later := func(when time.Time) {
		if when.After(at) {
			at = when
		}
	}
	for i := range t.StatusHistory {
		later(t.StatusHistory[i].ChangedAt)
	}
	if t.LastStatusChangeAt != nil {
		later(*t.LastStatusChangeAt) // also the end of a hold, which is not in the history
	}
	if t.Claim != nil {
		later(t.Claim.ExpiresAt)
	}
	if t.DeferUntil != nil {
		later(*t.DeferUntil)
	}
	if t.PRDReview != nil {
		later(t.PRDReview.At)
	}
	return at
}

// towardsGoal is the goal with its open subtasks and what they depend on, down
// to the last one. Without an open goal it is every open task.
func (b *board) towardsGoal() []*taskmodel.Task {
	in := map[bson.ObjectID]bool{}
	out := make([]*taskmodel.Task, 0, len(b.tasks))
	var next []*taskmodel.Task
	for i := range b.tasks {
		t := &b.tasks[i]
		out = append(out, t)
		if strings.EqualFold(t.Key, b.q.Goal) {
			in[t.ID], next = true, []*taskmodel.Task{t}
		}
	}
	if len(next) == 0 {
		return out
	}
	for len(next) > 0 {
		of := next[0]
		next = next[1:]
		for i := range b.tasks {
			t := &b.tasks[i]
			if !in[t.ID] && waitsFor(of, t) {
				in[t.ID], next = true, append(next, t)
			}
		}
	}
	return slices.DeleteFunc(out, func(t *taskmodel.Task) bool { return !in[t.ID] })
}
