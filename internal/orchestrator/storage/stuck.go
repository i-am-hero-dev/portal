package storage

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// patience is how long nobody may be on a task, or a free session may leave its
// assignment, before it counts as stuck.
const patience = 15 * time.Minute

// offGoalPatience is that time for a task in progress that the goal does not need.
const offGoalPatience = 30 * time.Minute

// stuckFields is what says whether a task stands still.
var stuckFields = []string{
	"key", "status", "heldFrom", fieldCreated, "statusHistory", "questions", "assignment", "lastAssignmentEnd", "claim", "reviewHold", "deferUntil",
	"prdReview.state", "prdReview.at", "dependsOn", "blockedBy", fieldParent, "scenarios", "verdicts", "prodChecks", "lastAnswers", "heldBy",
	"priority", "promptHolds", "refusals", "heldPassed", "heldLog", "claimStarts", "lastStatusChangeAt", "reading.answeredAt", "reading.expiresAt", "reading.ended",
}

// board is the open tasks of a project and who is on them at a moment.
type board struct {
	q       *orchestrator.StuckQuery
	tasks   []taskmodel.Task
	live    map[bson.ObjectID]bool // a run works on it or reviews it
	bound   map[bson.ObjectID]presence
	blocked map[bson.ObjectID]bool                    // it waits for another task
	parents map[bson.ObjectID]bool                    // it has an open subtask
	waiting map[bson.ObjectID]bool                    // a review sent it back to wait, for a deploy or a measurement
	pulls   map[bson.ObjectID]*deliverymodel.Delivery // of the tasks in review that have an open pull request
	merged  map[bson.ObjectID]*deliverymodel.Delivery // of those whose pull requests are all merged
	// toDeploy: of merged, those with a merge that is not on production, in a repo that is deployed
	toDeploy map[bson.ObjectID]bool
	checked  map[bson.ObjectID][]string // the manual scenarios that another task checks later
}

// Stuck implements orchestrator.Events.
func (e *Events) Stuck(ctx context.Context, q *orchestrator.StuckQuery) ([]model.Event, error) {
	b, err := e.board(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for _, look := range []func(context.Context, *board) ([]model.Event, error){
		e.unreviewed, e.untaken, e.withNobody, e.died, e.parkedClaims, e.stuckUnanswered, e.agreedAsked,
	} {
		found, lerr := look(ctx, b)
		if lerr != nil {
			return nil, lerr
		}
		out = append(out, found...)
	}
	if q.Holds != nil {
		on, herr := e.anybodyOn(ctx, b, q.HoldsTasks)
		if herr != nil {
			return nil, herr
		}
		if !on {
			out = append(out, *q.Holds)
		}
	}
	if err = e.addStatus(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	if err = e.addDecisions(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	if err = e.addHeads(ctx, q.ProjectID, out); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b model.Event) int { return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.TaskKey, b.TaskKey)) })
	return out, nil
}

func (e *Events) board(ctx context.Context, q *orchestrator.StuckQuery) (*board, error) {
	b := &board{q: q, live: map[bson.ObjectID]bool{}, parents: map[bson.ObjectID]bool{}}
	var err error
	b.tasks, err = find[taskmodel.Task](ctx, e.tasks, append(here(q.ProjectID),
		bson.E{Key: "status", Value: bson.D{{Key: "$nin", Value: append(taskmodel.ClosedStatuses(), taskmodel.StatusSomeday)}}}), stuckFields...)
	if err != nil {
		return nil, err
	}
	byID := make(map[bson.ObjectID]*taskmodel.Task, len(b.tasks))
	ids := make([]bson.ObjectID, len(b.tasks))
	for i := range b.tasks {
		t := &b.tasks[i]
		byID[t.ID], ids[i] = t, t.ID
		if t.ParentTaskID != nil {
			b.parents[*t.ParentTaskID] = true
		}
	}
	if b.blocked, err = e.blocked(ctx, byID); err != nil {
		return nil, err
	}
	if b.waiting, err = e.backsThatWait(ctx, slices.Collect(maps.Values(byID)), q.At); err != nil {
		return nil, err
	}
	if b.bound, err = e.boundTo(ctx, ids, q.At); err != nil {
		return nil, err
	}
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, liveOn(ids), fieldTask)
	for i := range runs {
		b.live[runs[i].TaskID] = true
	}
	return b, err
}

func liveOn(ids []bson.ObjectID) bson.D {
	return bson.D{{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: fieldRunState, Value: bson.D{{Key: opIn, Value: runnermodel.LiveStates}}}}
}

// taken: a session has it or was just at work on it, a run works on it, or somebody reviews it.
func (b *board) taken(t *taskmodel.Task) bool {
	return b.live[t.ID] || b.bound[t.ID].working || t.Claim.ActiveAt(b.q.At) || t.Assignment.ActiveAt(b.q.At) || t.ReviewHold.ActiveAt(b.q.At)
}

// startable: nobody has the task, and somebody could begin or go on with it now.
func (b *board) startable(t *taskmodel.Task) bool {
	return b.workable(t) && !b.taken(t) && !asksOwner(t) && !parked(t, b.q.At) && !beingRead(t, b.q.At)
}

// anybodyOn also looks at tasks that are closed: a commit of one can still wait
// for its review.
func (e *Events) anybodyOn(ctx context.Context, b *board, keys []string) (bool, error) {
	if len(keys) == 0 {
		return false, nil
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, append(here(b.q.ProjectID), bson.E{Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}), "claim", "assignment", "reviewHold")
	if err != nil {
		return false, err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		if b.taken(&tasks[i]) {
			return true, nil
		}
		ids[i] = tasks[i].ID
	}
	by, err := e.reviewers(ctx, b, tasks)
	if err != nil {
		return false, err
	}
	for i := range tasks {
		if by.stillReviews(&tasks[i], b.q.At) {
			return true, nil
		}
	}
	bound, err := e.boundTo(ctx, ids, b.q.At)
	if err != nil {
		return false, err
	}
	for _, p := range bound {
		if p.working {
			return true, nil
		}
	}
	return e.any(ctx, e.agentRuns, liveOn(ids))
}

// died: sessions that went silent on a task and still are, and tasks whose last
// run is over while nobody went on.
func (e *Events) died(ctx context.Context, b *board) ([]model.Event, error) {
	open := map[string]*taskmodel.Task{}
	var keys []string
	for i := range b.tasks {
		t := &b.tasks[i]
		if b.waiting[t.ID] || t.Status == taskmodel.StatusHold {
			continue // nobody is to be found for it yet
		}
		open[t.Key] = t
		if t.Status == taskmodel.StatusInProgress && !b.taken(t) && !asksOwner(t) {
			keys = append(keys, t.Key)
		}
	}
	silent, err := e.ofStalls(ctx, &orchestrator.EventQuery{ProjectID: b.q.ProjectID, ProjectKey: b.q.ProjectKey, Until: b.q.At})
	if err != nil {
		return nil, err
	}
	out := slices.DeleteFunc(silent, func(ev model.Event) bool { return open[ev.TaskKey] == nil })
	if len(keys) == 0 {
		return out, nil
	}
	runs, err := find[model.Run](ctx, e.own, bson.D{
		{Key: fieldProject, Value: b.q.ProjectID}, {Key: "role", Value: model.RoleExecutor}, {Key: fieldTaskKey, Value: bson.D{{Key: opIn, Value: keys}}}, {Key: "endedAt", Value: bson.D{{Key: "$ne", Value: nil}}},
	}, fieldTaskKey, "endedAt")
	if err != nil {
		return nil, err
	}
	last := map[string]time.Time{}
	for i := range runs {
		if at := runs[i].EndedAt; at.After(last[runs[i].TaskKey]) {
			last[runs[i].TaskKey] = at
		}
	}
	for key, at := range last {
		out = append(out, model.Event{Kind: model.EventRunOver, At: at, TaskKey: key})
	}
	return out, nil
}

// asksOwner: a question on it waits for the owner.
func asksOwner(t *taskmodel.Task) bool {
	if w := taskmodel.NewReviewWait(t, nil, nil); w != nil && w.Owner {
		return true
	}
	// An open split proposal waits for the owner too, as CriticalOpen and readyOf count it.
	return slices.ContainsFunc(t.Questions, func(q taskmodel.Question) bool { return q.WaitsForOwner() && q.IsSplitProposal() }) //nolint:gocritic // a few questions
}

// Told implements orchestrator.Events.
func (e *Events) Told(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]model.Run, error) {
	runs, err := find[model.Run](ctx, e.own, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "role", Value: model.RoleOrchestrator}, {Key: "at", Value: bson.D{{Key: opGte, Value: since}}},
	}, fieldRun, "through", "log.woke", "log.missed", "log.missedComments")
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(runs))
	for i := range runs {
		ids[i] = runs[i].RunID
	}
	done, err := e.Handled(ctx, ids)
	return slices.DeleteFunc(runs, func(r model.Run) bool { return !slices.Contains(done, r.RunID) }), err
}
