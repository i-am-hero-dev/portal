package storage

import (
	"cmp"
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ofCommit leaves out the decision rounds, see ofUnanswered.
var ofCommit = bson.E{Key: fieldDecision, Value: bson.D{{Key: opExists, Value: false}}}

// ofLostReviews: hosted reviews of a commit that ended without a verdict, such as one
// whose session did not start. The end takes the review off its task, so the task
// itself no longer tells of it.
func (e *Events) ofLostReviews(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{
		{Key: runnermodel.NoVerdictAtField, Value: during(q)}, {Key: "reviewCommit.projectID", Value: q.ProjectID}, ofCommit,
	}, fieldTask, runnermodel.NoVerdictAtField, "reviewCommit.sha", "reason")
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(runs))
	for i := range runs {
		ids[i] = runs[i].TaskID
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, append(here(q.ProjectID), bson.E{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}), "key", "status", "statusHistory", fieldCreated)
	if err != nil {
		return nil, err
	}
	of := make(map[bson.ObjectID]*taskmodel.Task, len(tasks))
	for i := range tasks {
		of[tasks[i].ID] = &tasks[i]
	}
	var out []model.Event
	for i := range runs {
		t, at := of[runs[i].TaskID], *runs[i].CommitReview.NoVerdictAt
		// Of a closed task only one that ended after it was closed: its commit may hold
		// the release.
		if t != nil && (!taskmodel.IsClosed(t.Status) || at.After(t.ClosedSince())) {
			out = append(out, model.Event{Kind: model.EventNoVerdict, At: at, TaskKey: t.Key, SHA: runs[i].CommitReview.SHA, Detail: cmp.Or(model.Plain(runs[i].Reason), "the reason is on the task")})
		}
	}
	return out, nil
}

// ranOut is the event of a review whose time was over in between.
func ranOut(q *orchestrator.EventQuery, key string, r *taskmodel.ReviewHold) []model.Event {
	if !inside(q, r.ExpiresAt) {
		return nil
	}
	return []model.Event{{Kind: model.EventNoVerdict, At: r.ExpiresAt, TaskKey: key, SessionID: r.SessionID, SHA: r.SHA}}
}

// lastLostReview is when the newest review of each task ended without a verdict.
func (e *Events) lastLostReview(ctx context.Context, tasks []taskmodel.Task) (map[bson.ObjectID]time.Time, error) {
	out := map[bson.ObjectID]time.Time{}
	if len(tasks) == 0 {
		return out, nil
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: runnermodel.NoVerdictAtField, Value: bson.D{{Key: opExists, Value: true}}}, ofCommit,
	}, fieldTask, runnermodel.NoVerdictAtField)
	for i := range runs {
		if at := *runs[i].CommitReview.NoVerdictAt; at.After(out[runs[i].TaskID]) {
			out[runs[i].TaskID] = at
		}
	}
	return out, err
}
