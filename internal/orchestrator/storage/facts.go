package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ orchestrator.RunFacts = (*Facts)(nil)

// Facts implements orchestrator.RunFacts from the runs the runner domain
// stores. It only reads: of
// the task too, for NoResult, and of the project's run defaults, for ReviewsAll.
type Facts struct {
	runs, own, tasks, comments, texts, defaults, reads *mongo.Collection

	seats *Events // for AtWork
}

// NewFacts creates it.
func NewFacts(ses *mg.Session) *Facts {
	return &Facts{
		runs: ses.Collection("agent_runs"), own: ses.Collection("orchestrator_runs"),
		tasks: ses.Collection("tasks"), comments: ses.Collection("task_comments"), texts: ses.Collection("task_description_history"),
		defaults: ses.Collection("run_defaults"), reads: ses.Collection("security_reads"), seats: NewEvents(ses),
	}
}

// costFields are what Run.Cost and Run.CostHours need, as in the runner's own
// read for the spend.
var costFields = []string{
	"live", fieldRunState, fieldCreated, "updatedAt", "sessionHigh",
	"steps.name", "steps.status", "steps.startedAt", "steps.endedAt", "steps.costUSD", "steps.models",
	"hosted.costUSD", "hosted.costHours", "hosted.costAt", "hosted.costWhole",
}

// activeSince: a run that is over and was neither written nor priced since a
// moment cost nothing since.
func activeSince(at time.Time) []bson.D {
	from := bson.D{{Key: opGte, Value: at}}
	return []bson.D{{{Key: "live", Value: true}}, {{Key: "updatedAt", Value: from}}, {{Key: "hosted.costAt", Value: from}}}
}

// Day implements orchestrator.RunFacts. It asks the runs themselves and not the
// hourly spend rows: those are per task, and the orchestrator's own run is not
// work on one.
func (f *Facts) Day(ctx context.Context, projectID bson.ObjectID, own []model.Run, reviews []*runnermodel.Run, from, recent time.Time) (*model.Day, error) {
	out, ids, roles := &model.Day{}, make([]bson.ObjectID, len(own)), make(map[bson.ObjectID]model.Role, len(own))
	stays := make(map[bson.ObjectID]bool)
	for i := range own {
		ids[i], roles[own[i].RunID] = own[i].RunID, own[i].Role
		stays[own[i].RunID] = own[i].Rules != ""
	}
	for _, r := range reviews {
		if _, counted := roles[r.ID]; !counted {
			addDay(&out.Reviews, r, from, recent)
		}
	}
	if err := f.addReads(ctx, projectID, &out.Reviews, from, recent); err != nil {
		return nil, err
	}
	if len(own) == 0 {
		return out, nil
	}
	runs, err := findWith[runnermodel.Run](ctx, f.runs, bson.D{
		{Key: "_id", Value: bson.D{{Key: opIn, Value: ids}}}, {Key: opOr, Value: activeSince(from)},
	}, options.Find().SetHint(bson.D{{Key: "_id", Value: 1}}), costFields...)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		if runs[i].Live {
			out.Live = append(out.Live, runs[i].ID)
		}
		spent := &out.Work
		if roles[runs[i].ID] == model.RoleReview {
			spent = &out.Reviews
		}
		addDay(spent, &runs[i], from, recent)
		if stays[runs[i].ID] {
			addDay(&out.Own, &runs[i], from, recent)
		}
	}
	return out, nil
}

func addDay(spent *model.Spent, r *runnermodel.Run, from, recent time.Time) {
	if r.Cost().Unknown > 0 {
		spent.UnpricedRuns++
	}
	to := from.AddDate(0, 0, 1)
	for _, h := range r.CostHours() {
		if h.Hour.Before(from) || !h.Hour.Before(to) {
			continue
		}
		spent.USD += h.USD
		spent.UnpricedTokens += h.UnpricedTokens
		if !h.Hour.Before(recent) {
			spent.Recent += h.USD
		}
	}
}

// Slots implements orchestrator.RunFacts.
func (f *Facts) Slots(ctx context.Context, prefix string) ([]string, error) {
	cur, err := f.runs.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "live", Value: true}, {Key: "slot", Value: bson.D{{Key: opExists, Value: true}, {Key: "$regex", Value: "^" + regexp.QuoteMeta(prefix)}}},
	}), options.Find().SetProjection(bson.D{{Key: "slot", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find places of live runs: %w", err)
	}
	var runs []runnermodel.Run
	if err = cur.All(ctx, &runs); err != nil {
		return nil, fmt.Errorf("decode places of live runs: %w", err)
	}
	out := make([]string, len(runs))
	for i := range runs {
		out[i] = runs[i].Slot
	}
	return out, nil
}

// Live implements orchestrator.RunFacts.
func (f *Facts) Live(ctx context.Context, runID bson.ObjectID) (*orchestrator.LiveRun, error) {
	var r runnermodel.Run
	err := f.runs.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: runID}}), options.FindOne().SetProjection(bson.D{
		{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}, {Key: "runnerName", Value: 1}, {Key: "cancelRequested", Value: 1}, {Key: fieldRunState, Value: 1},
		{Key: runnermodel.TickField, Value: 1}, {Key: runnermodel.FinishAtField, Value: 1}, {Key: runnermodel.FinishWhyField, Value: 1}, {Key: "sessionHigh", Value: 1}, {Key: "hosted.costUSD", Value: 1},
	})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, orchestrator.ErrNoRun
	}
	if err != nil {
		return nil, fmt.Errorf("find the live orchestrator run: %w", err)
	}
	l := &orchestrator.LiveRun{
		Machine: r.RunnerName, Stopping: r.CancelRequested, Ended: r.State == runnermodel.RunExited, OwnerID: r.Owner(), Others: r.Owner() != actor.OwnerOr(ctx, tenant.MustGet(ctx)),
		High: r.SessionHigh, USD: r.Hosted.CostUSD,
	}
	if job := r.Orchestrator; job != nil {
		l.Tick, l.Finishing, l.FinishWhy = job.Tick, job.FinishAt != nil, job.FinishWhy
		l.Idle = r.WaitsForTick() && !l.Finishing && !l.Stopping
		l.NoPlaceSince, _ = r.WaitsForPlace(utc.Now())
	}
	return l, nil
}

// ReviewsAll implements orchestrator.RunFacts.
func (f *Facts) ReviewsAll(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	n, err := f.defaults.CountDocuments(ctx, ofProject(ctx, projectID, bson.E{Key: "reviewEvery", Value: true}))
	if err != nil {
		return false, fmt.Errorf("read whether hand-overs are reviewed: %w", err)
	}
	return n > 0, nil
}
