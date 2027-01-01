package storage

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// CriticalOpen implements orchestrator.WorkEvents. Which step of a critical task is open decides
// who has it. One to start or a back is with a claim, an assignment or a run (held, readyOf),
// one in review with its reader (reviewsLeft): its author can still claim it. A question to
// the owner or a later date stops nothing.
func (e *Events) CriticalOpen(ctx context.Context, projectID bson.ObjectID, at time.Time, mayStart func(context.Context, *taskmodel.Task) error) (*orchestrator.CriticalStep, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil}, {Key: "priority", Value: taskmodel.PriorityCritical},
		{Key: "status", Value: bson.D{{Key: opIn, Value: bson.A{taskmodel.StatusTodo, taskmodel.StatusInProgress, taskmodel.StatusReview}}}},
	})
	if err != nil {
		return nil, err
	}
	var nobodys, reviews []taskmodel.Task
	for i := range rows {
		t := &rows[i]
		switch {
		case t.OwnerHolds() > 0, t.DeferUntil != nil && t.DeferUntil.After(at):
		case t.Status == taskmodel.StatusReview:
			reviews = append(reviews, *t)
		case !held(t, at):
			nobodys = append(nobodys, *t)
		}
	}
	if left, lerr := e.reviewsLeft(ctx, projectID, reviews, at); lerr != nil || left != nil {
		return left, lerr
	}
	if len(nobodys) == 0 {
		return nil, nil //nolint:nilnil // no step has nobody
	}
	ids, err := e.nextActions(ctx, projectID, at)
	if err != nil {
		return nil, err
	}
	nobodys = slices.DeleteFunc(nobodys, func(t taskmodel.Task) bool { return !slices.Contains(ids, t.ID) }) //nolint:gocritic // a few
	ready, err := e.readyOf(ctx, projectID, nobodys, at)
	if err != nil {
		return nil, err
	}
	for i := range ready {
		err = mayStart(ctx, &ready[i])
		if errors.Is(err, orchestrator.ErrTakenMeanwhile) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return e.criticalStep(ctx, &ready[i])
	}
	return nil, nil //nolint:nilnil // no step has nobody
}

func (e *Events) criticalStep(ctx context.Context, t *taskmodel.Task) (*orchestrator.CriticalStep, error) {
	sent, err := e.SentBack(ctx, t)
	if err != nil {
		return nil, err
	}
	step := orchestrator.CriticalToStart
	if sent {
		step = orchestrator.CriticalBack
	}
	return &orchestrator.CriticalStep{TaskKey: t.Key, Step: step}, nil
}
