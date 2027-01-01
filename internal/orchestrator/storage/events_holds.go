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

// ofEndedHolds: tasks whose hold ended and that have nobody since. The move back from hold
// is not in the status history, so nothing else tells of it: one to work on can be started,
// and one in review waits for a reviewer, or for its closing. One with an open decision asks
// for the answer to that, whoever has it.
func (e *Events) ofEndedHolds(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, append(here(q.ProjectID),
		bson.E{Key: "heldLog.at", Value: bson.D{{Key: opGte, Value: q.Since}}},
		bson.E{Key: "status", Value: bson.D{{Key: opIn, Value: bson.A{taskmodel.StatusTodo, taskmodel.StatusInProgress, taskmodel.StatusReview}}}},
	), "key", "status", "heldLog")
	if err != nil {
		return nil, err
	}
	ended := map[string]time.Time{}
	var asks []model.Event
	for i := range rows {
		if at := holdEnded(&rows[i]); inside(q, at) {
			ended[rows[i].Key] = at
			if rows[i].Status != taskmodel.StatusReview {
				asks = append(asks, model.Event{Kind: model.EventPosition, At: at, TaskKey: rows[i].Key})
			}
		}
	}
	if len(ended) == 0 {
		return nil, nil
	}
	if err = e.addDecisions(ctx, q.ProjectID, asks); err != nil {
		return nil, err
	}
	asks = slices.DeleteFunc(asks, func(ev model.Event) bool { return ev.Undecided == nil }) //nolint:gocritic // a few
	b, err := e.board(ctx, &orchestrator.StuckQuery{ProjectID: q.ProjectID, ProjectKey: q.ProjectKey, At: q.Until})
	if err != nil {
		return nil, err
	}
	var work, review []taskmodel.Task
	for i := range b.tasks {
		t := &b.tasks[i]
		switch {
		case ended[t.Key].IsZero():
		case t.Status == taskmodel.StatusReview:
			review = append(review, *t)
		case b.startable(t):
			work = append(work, *t)
		}
	}
	if len(work) > 0 {
		if work, err = e.withoutOthers(ctx, q.ProjectID, work, q.Until); err != nil {
			return nil, err
		}
		if work, err = e.withoutAuthorFirst(ctx, q, work); err != nil {
			return nil, err
		}
	}
	b.tasks = review
	out, err := e.unreviewed(ctx, b)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].At = ended[out[i].TaskKey]
	}
	for i := range work {
		out = append(out, model.Event{Kind: model.EventReady, At: ended[work[i].Key], TaskKey: work[i].Key, Unheld: true})
	}
	return append(out, asks...), nil
}

// holdEnded is when the last hold of the task ended; zero while it stands and without one.
func holdEnded(t *taskmodel.Task) time.Time {
	if len(t.HeldLog) == 0 {
		return time.Time{}
	}
	last := &t.HeldLog[len(t.HeldLog)-1]
	if !last.Ended && !last.Lifted {
		return time.Time{}
	}
	return last.At
}
