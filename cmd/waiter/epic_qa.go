package main

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	epicqatemporal "iamhero.dev/internal/epicqa/temporal"
	epicqawire "iamhero.dev/internal/epicqa/wire"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/reaction"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// registerEpicQA registers the start of QA rounds. The workflows are there also while no
// round starts by itself: one from before ends then.
func registerEpicQA(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, d *reactionDeps, planner *reaction.Planner, plan runnersvc.RunAllowance, log *zap.Logger) error {
	if err := epicqastore.New(ses).EnsureIndexes(ctx); err != nil {
		return err
	}
	if err := epicqastore.NewPending(ses).EnsureIndexes(ctx); err != nil {
		return err
	}
	runs := runnerstore.NewRunStorage(ses)
	rounds := epicqawire.Rounds(ses, &epicqawire.Outside{
		Commits: planner.Commits, Profiles: githubapp.RepoFiles{App: d.app}, Repos: planner.Settings.Repos,
		Runner: func(ctx context.Context, id bson.ObjectID) (string, error) { return lastRunner(ctx, runs, id) },
		Walks: &runnersvc.QAWalks{
			Budget: d.budget, Runs: runs, Machines: runnerstore.NewMongoStorage(ses),
			Workflows: runnertemporal.NewClient(d.runs), Plan: plan, Now: utc.Now,
		},
	}, log.Named("epicqa"))
	files := &epicqatemporal.FileStarter{TC: tc, Queue: cfg.Temporal.TaskQueue, On: cfg.EpicQA.On}
	sweep := &epicqatemporal.Sweep{
		Events:  epicqawire.Events(ses, tc, cfg.Temporal.TaskQueue, log),
		Filings: &epicqatemporal.Refile{Waiting: epicqastore.New(ses).Waiting, Start: files},
	}
	if cfg.EpicQA.On {
		sweep.Touched = taskstore.NewMongoStorage(ses, log).TouchedSince
	}
	// The filing announces the questions it adds: it needs the service's QuestionsChanged.
	creator, ok := d.tasks.Tasks.(epicqawire.Creator)
	if !ok {
		return errors.New("epic QA filing: the task service cannot announce new questions")
	}
	filer := &epicqatemporal.Filing{Filer: epicqawire.Filer(ses, creator, d.comments, cfg.App.BaseURL, log.Named("epicqa"))}
	epicqatemporal.Register(w, &epicqatemporal.Activity{On: cfg.EpicQA.On, Look: rounds.Look}, sweep, filer)
	if !cfg.EpicQA.On {
		return nil
	}
	return epicqatemporal.EnsureSweep(ctx, tc, cfg.Temporal.TaskQueue)
}
