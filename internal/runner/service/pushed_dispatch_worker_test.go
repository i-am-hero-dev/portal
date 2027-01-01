package service

import (
	"context"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/utc"
)

// worker is what the waiter registers. A review that is launched looks at once, as its
// workflow does.
func (w *dispatchWorld) worker() *reaction.Worker {
	m, hosted := w.mocks, w.hosted()
	planner := &reaction.Planner{Commits: m.commits, Settings: m.settings, Tiers: m.tiers, Reports: m.reports, Said: m.history, Deliveries: m.deliveries, Store: m.requests, Codex: func(ctx context.Context, t *taskmodel.Task, _ string) (bool, error) { return hosted.Reads(ctx, t) }}
	pushed := &reaction.Pushed{
		Tasks: m.tasks, Verdicts: m.verdicts, Records: m.byTask, Commits: m.commits, Deliveries: m.deliveries, GitHub: m.prHeads, Heads: m.liveHeads,
		Runner: func(context.Context, bson.ObjectID) (string, error) { return "bob", nil },
		Plan:   func(_ context.Context, in reaction.PlanInput) error { w.planNow(in); return nil },
		Again:  func(context.Context, bson.ObjectID, delivery.PushedWorkOf) error { return nil },
	}
	effects := &reaction.Effects{Records: m.records, Tasks: m.tasks, Said: m.said, Deliveries: m.deliveries, Owner: m.owner}
	seats := &reaction.Seats{Tasks: m.tasks, Comments: m.comments, Reviews: w.places(), Records: m.seats, Target: pushed}
	return &reaction.Worker{
		Planner: planner, Pushed: pushed, Effects: effects,
		Codex:    &reaction.Codex{Records: m.records, Sessions: &wire.HostedFirst{Hosted: hosted, Tasks: m.lookup, Open: m.sessions}, Room: m.room, Effects: effects, Seats: seats},
		Reviewer: &reaction.Reviewer{Records: m.records, Authors: m.authors, Seats: seats, Runs: &HostedRuns{Hosted: hosted, Tasks: m.tasks, ReviewRuns: &ReviewRuns{Budget: m.budget, Runs: m.runs, Workflows: quietWorkflows(w.t), Plan: w.plan.mock, Log: zap.NewNop(), Now: utc.Now}}},
		Launch: func(ctx context.Context, r *reaction.Record) error {
			_, err := w.dispatch(ctx, r)
			return err
		},
	}
}

// hosted starts the runs of both paths, the automatic one and start_review.
func (w *dispatchWorld) hosted() *CommitReviews {
	m := w.mocks
	return &CommitReviews{Budget: m.budget, Runs: m.runs, Worked: m.worked, Machines: m.machines, Comments: m.comments, Asked: m.byTask, Repos: m.settings.Repos, Workflows: quietWorkflows(w.t), Plan: w.plan.mock, Log: zap.NewNop(), Now: utc.Now}
}

func (w *dispatchWorld) dispatch(ctx context.Context, r *reaction.Record) (reaction.Step, error) {
	k := w.worker()
	if r.Review == tasktier.ReviewCodex {
		return k.Codex.Look(ctx, r.ID)
	}
	return k.Reviewer.Begin(ctx, r.ID, 0)
}

func (w *dispatchWorld) planNow(in reaction.PlanInput) {
	env := temporaltest.NewEnv()
	w.worker().Register(env)
	env.ExecuteWorkflow(reaction.PlanWorkflowName, in)
	require.NoError(w.t, env.GetWorkflowError())
}

// push plays a push of the fix, and what happens in the minutes after it.
func (w *dispatchWorld) push(pr int, at map[time.Duration]func()) {
	x := reaction.Push{Repo: "acme/shop", At: utc.Now(), PR: pr}
	if pr == 0 {
		x.SHAs = []string{fixSHA}
		w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: fixSHA, Title: "fix: rounding (DEMO-1)", OnDefault: true})
	} else {
		w.record.PRs = []deliverymodel.PR{{Repo: "acme/shop", Number: pr, Branch: "hero/DEMO-1", State: deliverymodel.PROpen, HeadSHA: fixSHA}}
	}
	env := temporaltest.NewEnv()
	w.worker().Register(env)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("pushed", x) }, 0)
	missed := len(at)
	for after, f := range at {
		env.RegisterDelayedCallback(func() { missed--; f() }, after)
	}
	env.ExecuteWorkflow(reaction.PushedWorkflowName, reaction.PushedInput{TenantID: "alice", TaskID: w.task.ID.Hex()})
	require.NoError(w.t, env.GetWorkflowError())
	require.Zero(w.t, missed, "steps that came after the end")
}

func (w *dispatchWorld) handOver() {
	c := *w.report
	c.CreatedAt, c.Report = utc.Now(), &taskmodel.Report{State: taskmodel.ReportReadyForReview, HolderID: c.AuthorID, Commits: []taskmodel.CommitRef{{SHA: fixSHA}}}
	w.report, w.task.Status = &c, taskmodel.StatusReview
	w.said = append(w.said, &c)
	w.planNow(reaction.PlanInput{TenantID: "alice", TaskID: w.task.ID.Hex(), Person: "bob"})
}
