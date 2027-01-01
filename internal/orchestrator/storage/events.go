package storage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	projectstore "iamhero.dev/internal/project/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

const (
	opGte        = "$gte"
	opIn         = "$in"
	opExists     = "$exists"
	opOr         = "$or"
	fieldID      = "_id"
	fieldTask    = "taskID"
	fieldTaskKey = "taskKey"
	fieldSession = "sessionID"
	fieldParent  = "parentTaskID"
	fieldCreated = "createdAt"
	fieldReview  = "review"
)

// noReview leaves out the time of reviews, which is kept for the spend: a
// reviewer did not hold the task. Every read of the intervals has it.
var noReview = bson.E{Key: fieldReview, Value: bson.D{{Key: "$ne", Value: true}}}

var _ orchestrator.Events = (*Events)(nil)

// Events implements orchestrator.Events. Of the collections of other domains it
// only reads.
type Events struct {
	own, tasks, comments, stalls, sessions, intervals, hooks, agentRuns, tokens, steps, lines, deliveries, messages, asks *mongo.Collection
	records                                                                                                               *deliverystore.Mongo

	// What the next actions are computed from, see nextActions.
	workingSet *taskstore.MongoStorage
	projects   *projectstore.MongoStorage
	tagHolds   *gtd.TagHoldMongoStorage

	testsNotOver TestsNotOver // nil = no review waits for tests, see WithTests
}

// NewEvents creates it.
func NewEvents(ses *mg.Session) *Events {
	return &Events{
		own: ses.Collection("orchestrator_runs"), tasks: ses.Collection("tasks"), comments: ses.Collection("task_comments"),
		stalls: ses.Collection("agent_stalls"), sessions: ses.Collection("agent_sessions"), intervals: ses.Collection("agent_session_tasks"), hooks: ses.Collection("agent_events"),
		agentRuns: ses.Collection("agent_runs"), tokens: ses.Collection("api_tokens"), steps: ses.Collection("release_steps"), lines: ses.Collection("release_lines"), deliveries: ses.Collection("task_deliveries"),
		messages: ses.Collection("agent_messages"), asks: ses.Collection(asksCollection), records: deliverystore.New(ses),
		workingSet: taskstore.NewMongoStorage(ses, zap.NewNop()), projects: projectstore.NewMongoStorage(ses, zap.NewNop()), tagHolds: gtd.NewTagHoldMongoStorage(ses),
	}
}

// Between implements orchestrator.Events.
func (e *Events) Between(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	var out []model.Event
	for _, read := range []func(context.Context, *orchestrator.EventQuery) ([]model.Event, error){
		e.ofTasks, e.ofComments, e.ofStalls, e.ofRuns, e.ofSessions, e.ofResting, e.ofAsks, e.Letters, e.ofSteps, e.ofMerges, e.ofLostReviews, e.ofUnanswered, e.ofDeclined, e.ofEndedHolds,
	} {
		events, err := read(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, events...)
	}
	if err := e.addStatus(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	if err := e.addDecisions(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	out, err := e.withoutWaiting(ctx, q, out)
	if err != nil {
		return nil, err
	}
	if err = e.addAuthors(ctx, q, out); err != nil {
		return nil, err
	}
	left, err := e.ofLeftBacks(ctx, q, out)
	if err != nil {
		return nil, err
	}
	out = append(out, left...)
	if out, err = e.withFreedBacks(ctx, q, out); err != nil {
		return nil, err
	}
	if err := e.markLeft(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	if err := e.addHeads(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b model.Event) int { return cmp.Or(a.At.Compare(b.At), strings.Compare(a.TaskKey, b.TaskKey)) })
	return out, nil
}

func during(q *orchestrator.EventQuery) bson.D {
	return bson.D{{Key: opGte, Value: q.Since}, {Key: "$lt", Value: q.Until}}
}

func inside(q *orchestrator.EventQuery, at time.Time) bool {
	return !at.Before(q.Since) && at.Before(q.Until)
}

// find reads the documents of the tenant that match, some fields of them.
func find[T any](ctx context.Context, c *mongo.Collection, filter bson.D, fields ...string) ([]T, error) {
	return findWith[T](ctx, c, filter, options.Find(), fields...)
}

func findWith[T any](ctx context.Context, c *mongo.Collection, filter bson.D, opts *options.FindOptionsBuilder, fields ...string) ([]T, error) {
	cur, err := c.Find(ctx, mg.MustWithTenant(ctx, filter), opts.SetProjection(fieldsOnly(fields)))
	if err != nil {
		return nil, fmt.Errorf("find orchestrator events in %s: %w", c.Name(), err)
	}
	var out []T
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode orchestrator events in %s: %w", c.Name(), err)
	}
	return out, nil
}

func fieldsOnly(fields []string) bson.D {
	proj := make(bson.D, 0, len(fields))
	for _, f := range fields {
		proj = append(proj, bson.E{Key: f, Value: 1})
	}
	return proj
}

// ofComments: verdicts, positions on a decision, and commands of the owner. The id of a comment holds
// its time to the second, so the ids bound the read.
func (e *Events) ofComments(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	rows, err := find[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldID, Value: bson.D{{Key: opGte, Value: bson.NewObjectIDFromTimestamp(q.Since.Add(-time.Minute))}}},
		{Key: fieldCreated, Value: during(q)}, {Key: "deletedAt", Value: nil}, {Key: "mergedFrom", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}},
		{Key: opOr, Value: bson.A{bson.D{{Key: fieldReview, Value: bson.D{{Key: "$ne", Value: nil}}}}, bson.D{{Key: "type", Value: bson.D{{Key: opIn, Value: bson.A{taskmodel.CommentCommand, taskmodel.CommentDecision}}}}}}},
	}, fieldTask, fieldCreated, "type", "authorID", "review.verdict", "review.foreign")
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(rows))
	for i := range rows {
		ids[i] = rows[i].TaskID
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: fieldProject, Value: q.ProjectID}, {Key: "deletedAt", Value: nil}}, "key")
	if err != nil {
		return nil, err
	}
	own, err := e.ownTokens(ctx, q)
	if err != nil {
		return nil, err
	}
	keys, taskOf := map[bson.ObjectID]string{}, map[string]bson.ObjectID{}
	for i := range tasks {
		keys[tasks[i].ID], taskOf[tasks[i].Key] = tasks[i].Key, tasks[i].ID
	}
	var out []model.Event
	for i := range rows {
		c := &rows[i]
		key, ok := keys[c.TaskID]
		switch {
		case !ok:
		case c.Review != nil && c.Review.Foreign: // it says nothing about the task
		case c.Review != nil:
			out = append(out, model.Event{Kind: model.EventVerdict, At: c.CreatedAt, TaskKey: key, Detail: c.Review.Verdict})
		case c.Type == taskmodel.CommentDecision:
			if !isOwn(own, c.AuthorID) {
				out = append(out, model.Event{Kind: model.EventPosition, At: c.CreatedAt, TaskKey: key})
			}
		default:
			out = append(out, model.Event{Kind: model.EventCommand, At: c.CreatedAt, TaskKey: key})
		}
	}
	return out, e.addRounds(ctx, out, taskOf)
}

// ofRuns: runs the orchestrator started that are over.
func (e *Events) ofRuns(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	rows, err := find[model.Run](ctx, e.own, bson.D{{Key: fieldProject, Value: q.ProjectID}, {Key: "endedAt", Value: during(q)}, {Key: "role", Value: bson.D{{Key: "$ne", Value: model.RoleOrchestrator}}}}, fieldTaskKey, "endedAt")
	out := make([]model.Event, len(rows))
	for i := range rows {
		out[i] = model.Event{Kind: model.EventRunOver, At: rows[i].EndedAt, TaskKey: rows[i].TaskKey}
	}
	return out, err
}
