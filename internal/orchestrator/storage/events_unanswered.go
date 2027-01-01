package storage

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const fieldDecision = "reviewCommit.decision"

// ofUnanswered: hosted decision rounds that ended without an answer since the last look.
func (e *Events) ofUnanswered(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	ended, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{
		{Key: runnermodel.NoVerdictAtField, Value: during(q)}, {Key: "reviewCommit.projectID", Value: q.ProjectID},
		{Key: fieldDecision, Value: bson.D{{Key: opExists, Value: true}}},
	}, fieldTask)
	if err != nil {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(ended))
	for i := range ended {
		ids[i] = ended[i].TaskID
	}
	out, err := e.unanswered(ctx, q.ProjectID, ids)
	// A comment is told in the window of its latest end: a task is picked up by any of them.
	return slices.DeleteFunc(out, func(ev model.Event) bool { return !inside(q, ev.At) }), err
}

// stuckUnanswered is that for the heartbeat: every open task whose comment still waits.
func (e *Events) stuckUnanswered(ctx context.Context, b *board) ([]model.Event, error) {
	ids := make([]bson.ObjectID, len(b.tasks))
	for i := range b.tasks {
		ids[i] = b.tasks[i].ID
	}
	return e.unanswered(ctx, b.q.ProjectID, ids)
}

// decisionRounds is what the hosted rounds for one comment came to.
type decisionRounds struct {
	task, comment bson.ObjectID
	live          bool
	silent        int // ends that count to the cap
	last          *model.Event
}

// unanswered has one event for each decision comment of these tasks that still waits, had a
// hosted round that ended without an answer and has none under way, as of now.
func (e *Events) unanswered(ctx context.Context, projectID bson.ObjectID, taskIDs []bson.ObjectID) ([]model.Event, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	rounds, err := e.roundsOf(ctx, taskIDs)
	if err != nil || len(rounds) == 0 {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(rounds))
	for i, r := range rounds {
		ids[i] = r.task
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, append(here(projectID), bson.E{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}},
		bson.E{Key: "status", Value: bson.D{{Key: "$nin", Value: taskmodel.ClosedStatuses()}}}), "key", "questions.positions.commentID", "questions.answeredWith",
		"questions.answeredAt", "questions.triage", "heldBy", "promptHolds")
	if err != nil {
		return nil, err
	}
	said, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "type", Value: bson.D{{Key: opIn, Value: bson.A{taskmodel.CommentDecision, taskmodel.CommentReview}}}}, {Key: "deletedAt", Value: nil},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), fieldTask, fieldCreated, "type", "authorID", "authorType", "authorName", "mergedFrom", "body")
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for _, r := range rounds {
		at := slices.IndexFunc(tasks, func(t taskmodel.Task) bool { return t.ID == r.task })
		if at < 0 || r.live || r.last == nil {
			continue
		}
		var comments []*taskmodel.Comment
		for i := range said {
			if said[i].TaskID == r.task {
				comments = append(comments, &said[i])
			}
		}
		// who holds counts for a prompt of iamhero only, which is neither model's own word
		if !taskmodel.DecisionWaits(comments, tasks[at].Questions, r.comment.Hex(), tasks[at].Prompts()[r.comment.Hex()]) {
			continue
		}
		ev := *r.last
		ev.TaskKey, ev.Spent = tasks[at].Key, r.silent >= runnermodel.MaxNoVerdict
		// a hold may have turned the sides since the round; only Codex is hosted for a decision
		asked := slices.IndexFunc(comments, func(c *taskmodel.Comment) bool { return c.ID == r.comment })
		if asked < 0 { // deleted, while a question that cites it is still being sorted
			continue
		}
		ev.OfClaude = tasks[at].AnswerOf(comments[asked]) == taskmodel.ModelClaude
		out = append(out, ev)
	}
	return out, nil
}

// roundsOf reads every hosted decision round of these tasks, per comment.
func (e *Events) roundsOf(ctx context.Context, taskIDs []bson.ObjectID) ([]*decisionRounds, error) {
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: taskIDs}}}, {Key: fieldDecision, Value: bson.D{{Key: opExists, Value: true}}},
	}, fieldTask, fieldRunState, "cancelRequested", "limit", fieldDecision, runnermodel.NoVerdictAtField)
	if err != nil {
		return nil, err
	}
	var out []*decisionRounds
	for i := range runs {
		run := &runs[i]
		comment := run.CommitReview.Decision
		n := slices.IndexFunc(out, func(r *decisionRounds) bool { return r.task == run.TaskID && r.comment == comment })
		if n < 0 {
			n, out = len(out), append(out, &decisionRounds{task: run.TaskID, comment: comment})
		}
		r := out[n]
		r.live = r.live || runnermodel.IsLive(run.State)
		if run.CountsAsSilent() {
			r.silent++
		}
		if at := run.CommitReview.NoVerdictAt; at != nil && (r.last == nil || at.After(r.last.At)) {
			r.last = &model.Event{Kind: model.EventUnanswered, At: *at, Detail: comment.Hex()}
		}
	}
	return out, nil
}
