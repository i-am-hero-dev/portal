package storage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ranks orders the priorities; one that is not known counts as medium.
var ranks = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}

const unranked = "medium"

// Nobody implements orchestrator.Events.
func (e *Events) Nobody(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]orchestrator.Unassigned, error) {
	rows, err := e.startable(ctx, projectID, at)
	if err != nil {
		return nil, err
	}
	of := make([]*taskmodel.Task, len(rows))
	for i := range rows {
		of[i] = &rows[i]
	}
	steps, err := e.Steps(ctx, of)
	if err != nil {
		return nil, err
	}
	backs, err := e.standingBacks(ctx, of) // those whose author is not known are in the list
	if err != nil {
		return nil, err
	}
	step := func(t *taskmodel.Task) orchestrator.Step {
		at, open := steps[t.ID]
		switch {
		case backs[t.ID] != nil && (at == orchestrator.StepApproved || at == orchestrator.StepOpenPR):
			return orchestrator.StepOpenPR
		case backs[t.ID] != nil:
			return orchestrator.StepBack
		case open:
			return at
		}
		return orchestrator.StepStart
	}
	// Critical first, above the order: the run's list is cut to a length.
	after := func(t *taskmodel.Task) int {
		if ranked(t) == taskmodel.PriorityCritical {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(rows, func(a, b taskmodel.Task) int { //nolint:gocritic // the signature of SortFunc
		return cmp.Or(cmp.Compare(after(&a), after(&b)), cmp.Compare(step(&a), step(&b)))
	})
	out := make([]orchestrator.Unassigned, len(rows))
	for i := range rows {
		at := step(&rows[i])
		out[i] = orchestrator.Unassigned{TaskKey: rows[i].Key, Priority: ranked(&rows[i]), Settle: at == orchestrator.StepText, Step: at}
	}
	return out, nil
}

// startable is the list of Nobody.
func (e *Events) startable(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]taskmodel.Task, error) {
	ids, err := e.nextActions(ctx, projectID, at)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil}}, append([]string{"priority", "claimStarts", "refusals", "firstHandOut", "claimLog.at"}, taskFields...)...)
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return held(&t, at) }) //nolint:gocritic // a few
	if rows, err = e.readyOf(ctx, projectID, rows, at); err != nil {
		return nil, err
	}
	// What a review sent back iamhero gives to its author.
	backs, err := e.Backs(ctx, idsOf(rows), nil, at)
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return backs[t.ID] != nil })
	slices.SortFunc(rows, func(a, b taskmodel.Task) int { //nolint:gocritic // the signature of SortFunc
		return cmp.Or(ranks[ranked(&a)]-ranks[ranked(&b)], a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.Key, b.Key))
	})
	return rows, nil
}

// readyOf keeps those of the next actions that somebody could start now, whoever holds
// them: no question to the owner, no wait for the PRD or a reader, no live run, no session
// at work on it, no back that waits for a deploy and no decision that waits for a model.
func (e *Events) readyOf(ctx context.Context, projectID bson.ObjectID, rows []taskmodel.Task, at time.Time) ([]taskmodel.Task, error) {
	rows = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { //nolint:gocritic // a few
		return t.OwnerHolds() > 0 || passive(&t, at)
	})
	return e.withoutOthers(ctx, projectID, rows, at)
}

// nextActions are the tasks to do or in progress that list_tasks shows as available,
// by the same rules: dependencies, dates, groups, tags on hold, the project.
func (e *Events) nextActions(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]bson.ObjectID, error) {
	tasks, err := e.workingSet.FindWorkingSetSlim(ctx, at.Add(-gtd.CompletedWindow))
	if err != nil {
		return nil, err
	}
	projects, err := e.projects.FindByTenant(ctx)
	if err != nil {
		return nil, fmt.Errorf("projects of the next actions: %w", err)
	}
	paused, err := e.tagHolds.OnHold(ctx)
	if err != nil {
		return nil, err
	}
	idx := gtd.NewIndex(tasks, projects, at).WithOnHold(paused)
	var ids []bson.ObjectID
	for _, t := range tasks {
		begun := t.Status == taskmodel.StatusTodo || t.Status == taskmodel.StatusInProgress
		if begun && t.ProjectID == projectID && idx.Available(t) {
			ids = append(ids, t.ID)
		}
	}
	return ids, nil
}

// textsBack says of which tasks a reader sent the text back that they have now, before
// anybody worked on them.
func (e *Events) textsBack(ctx context.Context, rows []taskmodel.Task) (map[bson.ObjectID]bool, error) {
	var backs []bson.ObjectID
	for i := range rows {
		if r := rows[i].Reading; r != nil && r.Outcome == taskmodel.ReadingBack && !rows[i].WorkedOnBefore() {
			backs = append(backs, rows[i].ID)
		}
	}
	if len(backs) == 0 {
		return nil, nil
	}
	texts, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: backs}}}}, "title", "description", "scenarios", "reading.hash", "reading.outcome")
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]bool{}
	for i := range texts {
		out[texts[i].ID] = texts[i].SentBackText() != nil
	}
	return out, nil
}

func idsOf(rows []taskmodel.Task) []bson.ObjectID {
	ids := make([]bson.ObjectID, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	return ids
}

// withoutOthers drops what a run or a session works on, also without a claim, and what
// waits for something its holder cannot do (afterBackOrDecision).
func (e *Events) withoutOthers(ctx context.Context, projectID bson.ObjectID, rows []taskmodel.Task, at time.Time) ([]taskmodel.Task, error) {
	ids := idsOf(rows)
	runs, err := find[runnermodel.Run](ctx, e.agentRuns, liveOn(ids), fieldTask)
	if err != nil {
		return nil, err
	}
	bound, err := e.boundTo(ctx, ids, at)
	if err != nil {
		return nil, err
	}
	taken := map[bson.ObjectID]bool{}
	for i := range runs {
		taken[runs[i].TaskID] = true
	}
	rows = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return taken[t.ID] || bound[t.ID].working }) //nolint:gocritic // a few
	return e.afterBackOrDecision(ctx, projectID, rows, at)
}

// afterBackOrDecision drops a back that waits for a deploy or a measurement, and what waits
// for a decision of the other model.
func (e *Events) afterBackOrDecision(ctx context.Context, projectID bson.ObjectID, rows []taskmodel.Task, at time.Time) ([]taskmodel.Task, error) {
	if len(rows) == 0 {
		return rows, nil
	}
	of := make([]*taskmodel.Task, len(rows))
	asked := make([]model.Event, len(rows))
	for i := range rows {
		of[i], asked[i] = &rows[i], model.Event{TaskKey: rows[i].Key, Status: rows[i].Status}
	}
	waiting, err := e.backsThatWait(ctx, of, at)
	if err != nil {
		return nil, err
	}
	if err = e.addDecisions(ctx, projectID, asked); err != nil {
		return nil, err
	}
	undecided := map[string]bool{}
	for i := range asked {
		undecided[asked[i].TaskKey] = asked[i].Undecided != nil
	}
	return slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return waiting[t.ID] || undecided[t.Key] }), nil //nolint:gocritic // a few
}

func ranked(t *taskmodel.Task) string {
	if _, known := ranks[t.Priority]; !known {
		return unranked
	}
	return t.Priority
}

// held: somebody has the task, or it waits for the owner.
func held(t *taskmodel.Task, at time.Time) bool {
	return t.Assignment.ActiveAt(at) || t.Claim.ActiveAt(at) || t.ReviewHold.ActiveAt(at) || asksOwner(t)
}

// beingRead: its text is with a reader, whose answer wakes a run.
func beingRead(t *taskmodel.Task, at time.Time) bool {
	r := t.Reading
	return r != nil && r.AnsweredAt == nil && r.Ended == "" && r.ExpiresAt.After(at)
}

// passive: the task waits for the PRD review or for a reader.
func passive(t *taskmodel.Task, at time.Time) bool {
	return t.PRDReview.Awaiting(at) || beingRead(t, at)
}
