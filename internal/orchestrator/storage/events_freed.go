package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// withFreedBacks adds the backs that nobody has and that no finished run was told of as such
// since a session last got them. They may become free long after the verdict, and iamhero found no
// session for them right before. This asks what the runs were told and not when it happened,
// so a run that was lost, or that somebody started by hand, takes nothing away.
//
// A back can be among the events as a task that can be started, because its date came or
// what it waited for was closed. That is dropped while a session has it, only its author may
// get it, its text is being read or nobody may start it: it is told when any session may.
// So is one that a run was told of in the same time without a holder, as when somebody only
// changed its status, unless somebody else moved it to in progress again in this window
// after that: the move is news of its own. With an open decision it asks for the answer instead.
func (e *Events) withFreedBacks(ctx context.Context, q *orchestrator.EventQuery, events []model.Event) ([]model.Event, error) {
	backs, err := e.UnheldBacks(ctx, &orchestrator.StuckQuery{ProjectID: q.ProjectID, ProjectKey: q.ProjectKey, At: q.Until}, forTasks(q))
	if err != nil {
		return nil, err
	}
	standing, err := e.readyBacks(ctx, q, events)
	if err != nil {
		return nil, err
	}
	of := map[string]*orchestrator.UnheldBack{}
	for i := range backs {
		of[backs[i].Task.Key] = &backs[i]
	}
	told, err := e.toldFree(ctx, q.ProjectID, backs)
	if err != nil {
		return nil, err
	}
	named, asked := map[string]bool{}, map[string]bool{}
	moved := map[string]time.Time{} // the newest move to in progress by somebody else, in this window
	for i := range events {
		asked[events[i].TaskKey] = asked[events[i].TaskKey] || events[i].Kind == model.EventPosition
		if ev := &events[i]; ev.ToProgress && ev.At.After(moved[ev.TaskKey]) {
			moved[ev.TaskKey] = ev.At
		}
	}
	events = slices.DeleteFunc(events, func(ev model.Event) bool { //nolint:gocritic // a few
		if ev.Kind != model.EventReady || !standing[ev.TaskKey] {
			return false
		}
		if ev.Undecided != nil {
			return asked[ev.TaskKey]
		}
		u := of[ev.TaskKey]
		if u != nil && !notYet(u, q.Until) && moved[ev.TaskKey].After(told[ev.TaskKey]) {
			return false // moved to in progress again after a run was told: news of its own
		}
		return u == nil || notYet(u, q.Until) || !told[ev.TaskKey].Before(u.FreeAfter())
	})
	for i := range events { // its decision comes first, whoever has it
		if ev := &events[i]; ev.Kind == model.EventReady && standing[ev.TaskKey] && ev.Undecided != nil {
			ev.Kind = model.EventPosition
		}
	}
	for i := range events {
		if ev := &events[i]; ev.Kind == model.EventReady {
			named[ev.TaskKey] = true
			if u := of[ev.TaskKey]; u != nil { // nobody has it, whatever the event knew of that
				ev.Unheld, ev.FreeAfter = true, u.FreeAfter()
			}
		}
	}
	backs = slices.DeleteFunc(backs, func(u orchestrator.UnheldBack) bool { //nolint:gocritic // a few
		return named[u.Task.Key] || notYet(&u, q.Until)
	})
	for i := range backs {
		t, after := backs[i].Task, backs[i].FreeAfter()
		if told[t.Key].Before(after) {
			events = append(events, model.Event{Kind: model.EventReady, At: after, TaskKey: t.Key, Status: t.Status, Unheld: true, FreeAfter: after})
		}
	}
	return events, nil
}

// notYet: this look, which reads the events before until, names the back to no run as one
// that can be started. Its session gets it or may still get it, its text is being read, or the
// back itself or the end of its last wait is newer than the look: then the next look tells it, and
// a run that was told now would hear of the same free time twice.
func notYet(u *orchestrator.UnheldBack, until time.Time) bool {
	return u.Unsent || !u.At.Before(until) || !u.Ready.Before(until) || u.Author.AuthorFirst() || beingRead(u.Task, until)
}

// readyBacks are the keys of the tasks that can be started, by the events, and that a review
// sent back, whether or not a session has them now.
func (e *Events) readyBacks(ctx context.Context, q *orchestrator.EventQuery, events []model.Event) (map[string]bool, error) {
	var keys []string
	for i := range events {
		if events[i].Kind == model.EventReady {
			keys = append(keys, events[i].TaskKey)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldProject, Value: q.ProjectID}, {Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: "deletedAt", Value: nil}}, "key")
	if err != nil {
		return nil, err
	}
	tasks := make([]*taskmodel.Task, len(rows))
	for i := range rows {
		tasks[i] = &rows[i]
	}
	backs, err := e.standingBacks(ctx, tasks)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, t := range tasks {
		out[t.Key] = backs[t.ID] != nil
	}
	return out, nil
}

// toldFree is the newest UnheldBack.FreeAfter of each back that finished runs were told of.
func (e *Events) toldFree(ctx context.Context, projectID bson.ObjectID, backs []orchestrator.UnheldBack) (map[string]time.Time, error) {
	if len(backs) == 0 {
		return nil, nil
	}
	keys, oldest := make([]string, len(backs)), backs[0].At
	for i := range backs {
		keys[i] = backs[i].Task.Key
		if backs[i].At.Before(oldest) {
			oldest = backs[i].At
		}
	}
	runs, err := find[model.Run](ctx, e.own, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "role", Value: model.RoleOrchestrator},
		{Key: "log.told", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "taskKey", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: "after", Value: bson.D{{Key: opGte, Value: oldest}}}}}}},
	}, fieldRun, "log.told")
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(runs))
	for i := range runs {
		ids[i] = runs[i].RunID
	}
	done, err := e.Handled(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for i := range runs {
		if !slices.Contains(done, runs[i].RunID) {
			continue
		}
		for _, w := range runs[i].Log.Told {
			if w.After.After(out[w.TaskKey]) {
				out[w.TaskKey] = w.After
			}
		}
	}
	return out, nil
}
