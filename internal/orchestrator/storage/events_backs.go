package storage

import (
	"context"
	"slices"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ofLeftBacks: the tasks of the backs among the events that nobody has. iamhero hands a
// back out before the events are read, so no session could take these: each can be started,
// like any other task. addAuthors has said who has the others. That an assignment ran out
// or was declined is told beside it: only this event counts for the queue.
func (e *Events) ofLeftBacks(ctx context.Context, q *orchestrator.EventQuery, events []model.Event) ([]model.Event, error) {
	left, told := map[string]time.Time{}, map[string]bool{}
	for i := range events {
		switch ev := &events[i]; {
		case ev.Kind == model.EventReady:
			told[ev.TaskKey] = true
		case cameBack(ev) && !ev.Claimed && !ev.OnHold && ev.AssignedTo == "" && ev.At.After(left[ev.TaskKey]):
			left[ev.TaskKey] = ev.At
		}
	}
	for key := range told {
		delete(left, key)
	}
	if len(left) == 0 {
		return nil, nil
	}
	b, err := e.board(ctx, &orchestrator.StuckQuery{ProjectID: q.ProjectID, ProjectKey: q.ProjectKey, At: q.Until})
	if err != nil {
		return nil, err
	}
	b.tasks = slices.DeleteFunc(b.tasks, func(t taskmodel.Task) bool { return left[t.Key].IsZero() || !b.startable(&t) })
	tasks, err := e.withoutAuthorFirst(ctx, q, b.tasks)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for i := range tasks {
		t := &tasks[i]
		out = append(out, model.Event{Kind: model.EventReady, At: left[t.Key], TaskKey: t.Key, Status: t.Status, Unheld: true})
	}
	return out, e.addDecisions(ctx, q.ProjectID, out)
}

// withoutAuthorFirst drops the backs that nobody but their author may get now: a run could
// give them to no other session.
func (e *Events) withoutAuthorFirst(ctx context.Context, q *orchestrator.EventQuery, tasks []taskmodel.Task) ([]taskmodel.Task, error) {
	backs, err := e.Backs(ctx, idsOf(tasks), forTasks(q), q.Until)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tasks, func(t taskmodel.Task) bool { return backs[t.ID].AuthorFirst() }), nil
}

// forTasks are the sessions that get tasks: without those that only review.
func forTasks(q *orchestrator.EventQuery) []string {
	return slices.DeleteFunc(slices.Clone(q.Sessions), func(id string) bool { return slices.Contains(q.Reviewers, id) })
}
