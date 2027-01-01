package storage

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	apitoken "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// taskFields is what the events of a task are read from.
var taskFields = []string{
	"key", "status", "heldFrom", fieldCreated, "createdBy", "statusHistory", "questions",
	"assignment", "lastAssignmentEnd", "claim", "reviewHold", "heldLog", "deferUntil", "prdReview.state", "prdReview.at", "dependsOn", "blockedBy", "heldPassed",
	"reading.id", "reading.outcome", "reading.answeredAt", "reading.expiresAt", "reading.ended", "reading.noReader", "reading.readableAt",
}

// ofTasks derives the events that a task itself records.
func (e *Events) ofTasks(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	times := []string{fieldCreated, "statusHistory.changedAt", "questions.answeredAt", "assignment.expiresAt", "reviewHold.expiresAt", "heldLog.at", "deferUntil", "prdReview.at", "reading.answeredAt", "reading.expiresAt", "reading.readableAt"}
	touched := make(bson.A, 0, len(times))
	for _, f := range times {
		touched = append(touched, bson.D{{Key: f, Value: bson.D{{Key: opGte, Value: q.Since}}}})
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldProject, Value: q.ProjectID}, {Key: "deletedAt", Value: nil}, {Key: opOr, Value: touched}}, taskFields...)
	if err != nil {
		return nil, err
	}
	own, err := e.ownTokens(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	ready := map[bson.ObjectID]time.Time{} // when a task could be started, but for its dependencies
	todo := map[bson.ObjectID]*taskmodel.Task{}
	for i := range tasks {
		t := &tasks[i]
		out = append(out, changes(q, t, own)...)
		if at, ok := startable(q, t, own); ok {
			ready[t.ID], todo[t.ID] = at, t
		}
	}
	if err = e.unblocked(ctx, q, own, ready, todo); err != nil {
		return nil, err
	}
	blocked, err := e.blocked(ctx, todo)
	if err != nil {
		return nil, err
	}
	if len(ready) == 0 {
		return out, nil
	}
	elsewhere, err := e.workedOnElsewhere(ctx, ready)
	if err != nil {
		return nil, err
	}
	for id, at := range ready {
		if t := todo[id]; !blocked[id] {
			out = append(out, model.Event{Kind: model.EventReady, At: at, TaskKey: t.Key, Unheld: !held(t, q.Until) && !elsewhere[id]})
		}
	}
	return out, nil
}

// workedOnElsewhere returns which of the tasks have an open subtask or a live run.
func (e *Events) workedOnElsewhere(ctx context.Context, tasks map[bson.ObjectID]time.Time) (map[bson.ObjectID]bool, error) {
	ids := slices.Collect(maps.Keys(tasks))
	out := map[bson.ObjectID]bool{}
	subs, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldParent, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil}, {Key: "status", Value: bson.D{{Key: "$nin", Value: taskmodel.ClosedStatuses()}}},
	}, fieldParent)
	if err != nil {
		return nil, err
	}
	for i := range subs {
		out[*subs[i].ParentTaskID] = true
	}
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, liveOn(ids), fieldTask)
	for i := range runs {
		out[runs[i].TaskID] = true
	}
	return out, err
}

// changes are the events of one task that need no other task.
func changes(q *orchestrator.EventQuery, t *taskmodel.Task, own []string) []model.Event {
	var out []model.Event
	add := func(kind model.EventKind, at time.Time, session, detail string) {
		if inside(q, at) {
			out = append(out, model.Event{Kind: kind, At: at, TaskKey: t.Key, SessionID: session, Detail: detail})
		}
	}
	toProgress := func(at time.Time) {
		if n := len(out); n > 0 && inside(q, at) {
			out[n-1].ToProgress = true
		}
	}
	for i := range t.StatusHistory {
		c := &t.StatusHistory[i]
		switch {
		case isOwn(own, c.ChangedBy):
		case taskmodel.IsClosed(c.To):
			add(model.EventClosed, c.ChangedAt, "", "")
		case c.To == taskmodel.StatusReview && !c.Auto: // a direct close only passes through it
			add(model.EventReview, c.ChangedAt, "", "")
		case c.From == taskmodel.StatusReview:
			add(model.EventBack, c.ChangedAt, "", "")
			if c.To == taskmodel.StatusInProgress {
				toProgress(c.ChangedAt)
			}
		case c.To == taskmodel.StatusInProgress && c.From != c.To && !c.Auto: // not a snooze, not a direct close passing through
			// From todo, hold or a closed status, by a person, an agent or automation. With
			// no holder it can be started like a back (ofLeftBacks); claim_task's own move
			// has its holder and stays a line.
			add(model.EventMoved, c.ChangedAt, "", "")
			toProgress(c.ChangedAt)
		}
	}
	for i := range t.Questions {
		// An answer from a chat was given to the agent that recorded it.
		if a := &t.Questions[i]; a.AnsweredAt != nil && a.AnsweredWith != taskmodel.AnswerChat && a.AnsweredWith != taskmodel.AnswerMoot && a.AnsweredWith != taskmodel.AnswerAgreed {
			add(model.EventAnswer, *a.AnsweredAt, "", a.ID)
		}
	}
	closed := taskmodel.IsClosed(t.Status)
	if a := t.Assignment; a != nil && !closed && !t.Claim.ActiveAt(q.Until) {
		add(model.EventUntaken, untakenSince(t), a.SessionID, "")
	}
	// Of a closed task only a review that ran out after it was closed: its commit
	// may hold the release.
	if r := t.ReviewHold; r != nil && (!closed || r.ExpiresAt.After(t.ClosedSince())) {
		out = append(out, ranOut(q, t.Key, r)...)
	}
	if r := t.Reading; r != nil && !closed {
		switch {
		case r.AnsweredAt != nil:
			add(model.EventRead, *r.AnsweredAt, "", r.Outcome)
		case t.Claim.ActiveAt(q.Until): // it is worked on already
		case r.NoReader && r.ReadableAt != nil:
			add(model.EventReadable, *r.ReadableAt, "", "")
		case r.Ended == "":
			add(model.EventUnread, r.ExpiresAt, "", "")
		}
	}
	return out
}

// lastClosed is when somebody else closed the task; zero when it is open. What
// waited for a task the orchestrator closed itself, it saw in that run.
func lastClosed(t *taskmodel.Task, own []string) time.Time {
	if !taskmodel.IsClosed(t.Status) || len(t.StatusHistory) == 0 {
		return time.Time{}
	}
	last := &t.StatusHistory[len(t.StatusHistory)-1]
	if isOwn(own, last.ChangedBy) {
		return time.Time{}
	}
	return last.ChangedAt
}

// startable returns when a task got everything a start needs but its
// dependencies, if that was in the time asked about.
func startable(q *orchestrator.EventQuery, t *taskmodel.Task, own []string) (time.Time, bool) {
	if !waits(q, t) {
		return time.Time{}, false
	}
	at := t.CreatedAt
	mine := t.CreatedBy != nil && isOwn(own, t.CreatedBy.ID)
	later := func(when time.Time, byOwn bool) {
		if when.After(at) {
			at, mine = when, byOwn
		}
	}
	for i := range t.StatusHistory {
		// A task that review sent back is its own event.
		if c := &t.StatusHistory[i]; c.To == taskmodel.StatusTodo {
			later(c.ChangedAt, isOwn(own, c.ChangedBy) || c.From == taskmodel.StatusReview)
		}
	}
	if t.DeferUntil != nil {
		later(*t.DeferUntil, false)
	}
	if t.PRDReview != nil {
		later(t.PRDReview.At, false)
	}
	return at, !mine && inside(q, at)
}

// waits says whether a task is to do and nothing in itself holds it.
func waits(q *orchestrator.EventQuery, t *taskmodel.Task) bool {
	return t.WorkStatus() == taskmodel.StatusTodo && (t.DeferUntil == nil || t.DeferUntil.Before(q.Until)) && !t.PRDReview.Awaiting(q.Until)
}

// ownTokens are the ids of the tokens of the orchestrator's own runs: what was
// done with one is no news to it. A token is deleted a day after its run
// started, so the runs since then keep the ids too.
func (e *Events) ownTokens(ctx context.Context, q *orchestrator.EventQuery) ([]string, error) {
	rows, err := find[apitoken.Token](ctx, e.tokens, bson.D{
		{Key: "runID", Value: bson.D{{Key: "$gt", Value: ""}}}, {Key: "runRole", Value: apitoken.RoleOrchestrator}, {Key: "projectID", Value: q.ProjectID.Hex()},
	}, fieldID)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].ID.Hex()
	}
	own, err := find[model.Run](ctx, e.own, bson.D{{Key: fieldProject, Value: q.ProjectID}, {Key: "at", Value: bson.D{{Key: opGte, Value: q.Since}}}, {Key: "role", Value: model.RoleOrchestrator}}, fieldRun, fieldHost)
	if err != nil || len(own) == 0 {
		return out, err
	}
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: model.Hosts(own)}}}}, "orchestrator.tokenIDs")
	for i := range runs {
		if job := runs[i].Orchestrator; job != nil {
			out = append(out, job.TokenIDs...)
		}
	}
	return out, err
}

func isOwn(tokens []string, actorID string) bool {
	return slices.Contains(tokens, actor.Actor{ID: actorID}.KeyID())
}

// addStatus tells what became of the tasks since.
func (e *Events) addStatus(ctx context.Context, projectID bson.ObjectID, events []model.Event) error {
	keys := []string{}
	for i := range events {
		if k := events[i].TaskKey; k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil}}, "key", "status", "statusHistory")
	if err != nil {
		return err
	}
	for i := range events {
		if n := slices.IndexFunc(rows, func(t taskmodel.Task) bool { return strings.EqualFold(t.Key, events[i].TaskKey) }); n >= 0 {
			events[i].Status, events[i].ClosedAt = rows[n].Status, lastClosed(&rows[n], nil)
		}
	}
	return nil
}
