// Package main — reactions.go runs the automatic reviews: it plans the reviews
// of a hand-over, starts a run per review on the person's machine, and acts on
// the verdict.
package main

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/automerge"
	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/prheads"
	projectstore "iamhero.dev/internal/project/storage"
	pushwiring "iamhero.dev/internal/push/wiring"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	"iamhero.dev/internal/task/endcause"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// reactionDeps are the parts auto-merge has built already.
type reactionDeps struct {
	app      *githubapp.AppClient
	tiers    reaction.Tiers
	settings autoMergeSettings
	tasks    automerge.ServiceTasks
	comments *tasksvc.CommentServiceImpl
	said     *deliverystore.Said
	runs     client.Client // the runs namespace
	rdb      *redis.Client
	projects *projectstore.MongoStorage
	pub      event.Publisher
	budget   runnersvc.ReviewBudget
	moves    *reaction.HeadMoved // told how to end the reviews of replaced commits
	blocked  reaction.Blocked    // filled here: ends the reviews of a head that conflicts
}

// reviewTasks adds the review comment to what auto-merge does with a task.
type reviewTasks struct{ automerge.ServiceTasks }

func (r reviewTasks) Review(ctx context.Context, id bson.ObjectID, rv *taskmodel.Review) error {
	_, err := r.Comments.CreateReview(ctx, id.Hex(), rv)
	return err
}

// wireReactions registers the workflows and returns what auto-merge asks before a
// merge, and what holds the closing of a task.
func wireReactions(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, d *reactionDeps, log *zap.Logger) (merges *automerge.HeadGate, closes *reaction.Gate, err error) {
	log = log.Named("reaction")
	store := reaction.NewStore(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, nil, err
	}
	plans, err := newPlans(ses, d.projects, d.pub, log)
	if err != nil {
		return nil, nil, fmt.Errorf("plans for reviews: %w", err)
	}
	ents, err := entitlements.New(entitlements.Config{Plans: plans, Counters: entitlements.NewRedisCounters(d.rdb), Logger: log})
	if err != nil {
		return nil, nil, fmt.Errorf("allowance for reviews: %w", err)
	}
	pushSvc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return nil, nil, fmt.Errorf("push for reviews: %w", err)
	}
	runStore := runnerstore.NewRunStorage(ses)
	planner := reactionwire.Planner(ses, d.tiers, githubapp.CommitFinder{App: d.app}, store, d.settings.Repos, log)
	start := &reaction.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue, Ask: testtrain.Asker(ses, cfg.TestTrain.On)}
	tasks := d.tasks
	tasks.Heads, tasks.Backs = deliverysvc.Commits{Storage: deliverystore.New(ses)}, store
	stands := reactionwire.NewStands(ses, tasks.Tasks, d.rdb, cfg.App.BaseURL, log)
	effects := &reaction.Effects{
		Records: store, Tasks: reviewTasks{tasks}, Said: d.said, Deliveries: deliverystore.New(ses),
		Merge: automerge.NewStarter(tc, cfg.Temporal.TaskQueue, d.settings.Enabled), Owner: pushSvc,
		OKStands: stands.OKStands, File: stands.File,
	}
	hosted := &runnersvc.CommitReviews{
		Logins: &runnersvc.ClaudeLogins{Limits: runnerstore.NewRunStorage(ses), Endpoints: runnerstore.NewEndpointStorage(ses), Now: utc.Now},
		Budget: d.budget, Runs: runStore, Worked: runStore, Machines: runnerstore.NewMongoStorage(ses), Comments: taskstore.NewCommentMongoStorage(ses, log),
		Checks: taskstore.NewMongoStorage(ses, log).FindChecks, Asked: store,
		Repos: planner.Settings.Repos, Workflows: runnertemporal.NewClient(d.runs), Plan: ents, Log: log, Now: utc.Now,
		Decide: func(ctx context.Context, taskID, back bson.ObjectID, text string) (*taskmodel.Comment, error) {
			return d.tasks.Comments.AskOnce(ctx, taskID.Hex(), back, text)
		},
	}
	planner.GitHub = githubapp.PRHeadsAPI{App: d.app}
	planner.Codex = func(ctx context.Context, t *taskmodel.Task, person string) (bool, error) {
		return hosted.Reads(actor.WithOwner(ctx, person), t)
	}
	seats := &reaction.Seats{
		Tasks: tasks, Comments: taskstore.NewCommentMongoStorage(ses, log), Records: store,
		Reviews: tasksvc.NewHandoffService(taskstore.NewMongoStorage(ses, log), taskstore.NewCommentMongoStorage(ses, log), d.pub, endcause.Hold{Messages: agentmsgstore.New(ses)}, log),
	}
	effects.Seats = seats
	// Its gate is set below, when it is built.
	note := &automerge.MergeNote{Merges: githubapp.MergeOfMainAPI{App: d.app}}
	codex, err := codexReviews(ses, d, store, effects, hosted, note.Of, log)
	if err != nil {
		return nil, nil, err
	}
	comments, workers := taskstore.NewCommentMongoStorage(ses, log), reactionwire.Workers(ses, log)
	pushed := &reaction.Pushed{
		Tasks: effects.Tasks, Verdicts: comments, Records: store, Commits: planner.Commits, Deliveries: effects.Deliveries, GitHub: githubapp.PRHeadsAPI{App: d.app},
		Heads: &prheads.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}, Plan: start.Plan, Again: start.Pushed,
		Runner: func(ctx context.Context, id bson.ObjectID) (string, error) { return lastRunner(ctx, runStore, id) },
	}
	seats.Target = pushed
	trains, err := newTestTrains(ctx, tc, cfg, ses, d)
	if err != nil {
		return nil, nil, err
	}
	reviews := &reaction.Worker{
		Trains:  trains,
		Pushed:  pushed,
		Planner: planner,
		Reviewer: &reaction.Reviewer{
			Records: store, Authors: workers, Seats: seats,
			Runs: &runnersvc.HostedRuns{Hosted: hosted, Tasks: tasks, Note: note.Of, ReviewRuns: &runnersvc.ReviewRuns{Rounds: func(ctx context.Context, id bson.ObjectID) error {
				t, terr := tasks.Get(ctx, id)
				if terr != nil {
					return terr
				}
				return hosted.LimitOfBacks(ctx, t)
			}, Budget: d.budget, Runs: runStore, Workflows: runnertemporal.NewClient(d.runs), Plan: ents, Log: log, Now: utc.Now}},
		},
		Codex:   codex,
		Effects: effects,
		Launch:  start.Launch,
		Epics: &runnersvc.EpicReviews{
			Budget: d.budget, Runs: runStore, Worked: runStore, Merged: deliverystore.New(ses), Machines: runnerstore.NewMongoStorage(ses), Tasks: taskstore.NewMongoStorage(ses, log), Comments: taskstore.NewCommentMongoStorage(ses, log),
			Repos: planner.Settings.Repos, Workflows: runnertemporal.NewClient(d.runs), Plan: ents, Log: log, Now: utc.Now,
		},
	}
	stopper := &reaction.Stopper{Records: store, Deliveries: effects.Deliveries, Codex: codex, Reviewer: reviews.Reviewer, Wake: reaction.Waker(tc), Log: log}
	planner.Stop, d.moves.Replaced = stopper.Stop, stopper.HeadsReplaced
	d.blocked = reaction.Blocked{Records: store, Stop: stopper.Stop, Tasks: taskstore.NewMongoStorage(ses, log), Holds: seats.Reviews, Hosted: hosted}
	reviews.Register(w)
	if err = registerEpicQA(ctx, w, tc, cfg, ses, d, planner, ents, log); err != nil {
		return nil, nil, err
	}
	checks := reactionwire.NewChecks(ses, tasks.Tasks, d.comments, d.rdb, cfg.App.BaseURL, log)
	if err = registerSweep(ctx, w, tc, cfg, reaction.Sweeper{Lost: lostPlans(cfg, ses), Resume: start.Resume, File: checks.FilePending, Return: returnBacks(ses, tasks.Tasks, d.comments, githubapp.PRHeadsAPI{App: d.app}, log)}); err != nil {
		return nil, nil, err
	}
	if err = registerTestLooker(w, cfg, ses, d, tasks, reviews.StartTested, log); err != nil {
		return nil, nil, err
	}
	log.Info("automatic reviews registered")
	second := &reaction.SecondOpinion{Workers: workers, Commits: planner.Commits, Comments: comments, Codex: runStore, Picked: hosted.Picked}
	closes = &reaction.Gate{Records: store, Plan: planner, Said: comments, Filed: comments, Again: start.HandedOver, Ask: func(ctx context.Context, t *taskmodel.Task, h reaction.Head) error {
		person, perr := lastRunner(ctx, runStore, t.ID)
		if perr != nil {
			return perr
		}
		return start.HeadWaits(ctx, t, person, h)
	}}
	gate := &automerge.HeadGate{Verdicts: comments, Records: store, Models: second, Asked: closes}
	note.OK = gate
	return gate, closes, nil
}

// lastRunner is the person whose machine worked on the task last; "" = no run.
func lastRunner(ctx context.Context, runs *runnerstore.RunStorage, taskID bson.ObjectID) (string, error) {
	rs, err := runs.ListByTask(ctx, taskID, 1)
	if err != nil || len(rs) == 0 {
		return "", err
	}
	return rs[0].Owner(), nil
}
