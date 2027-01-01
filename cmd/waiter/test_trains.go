package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/automerge"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/reaction"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// newTestTrains queues the tests of a hand-over before its reviews start, nil while the
// train is switched off: then no review waits for tests.
func newTestTrains(ctx context.Context, tc client.Client, cfg *config.Config, ses *mg.Session, d *reactionDeps) (reaction.Trains, error) {
	if !cfg.TestTrain.On {
		return nil, nil //nolint:nilnil // no trains is an answer
	}
	trains, jobs := testtrain.NewPlans(ses), testtrain.NewStore(ses)
	if err := trains.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	if err := jobs.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	follow := &testtrain.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}
	return &testtrain.Planner{Source: githubapp.TestKinds{App: d.app}, Jobs: jobs, Trains: trains, Watch: follow.Watch}, nil
}

// testsNotOver is testtrain.Board.NotOver for the hand-out, which asks for no plan itself.
func testsNotOver(ses *mg.Session, on bool, source testtrain.Source, log *zap.Logger) func(context.Context, *taskmodel.Task, []string) (bool, error) {
	repos := autoMergeSettings{routes: eventstore.NewMongoStorage(ses)}.Repos
	return handOutBoard(testtrain.NewPlans(ses), testtrain.NewStore(ses), taskstore.NewCommentMongoStorage(ses, log), on, source, repos).NotOver
}

// handOutBoard is the board of testsNotOver over what it reads.
func handOutBoard(trains testtrain.PlanReader, jobs *testtrain.Store, reports testtrain.HandOvers, on bool, source testtrain.Source, repos func(context.Context, bson.ObjectID) ([]string, error)) *testtrain.Board {
	return &testtrain.Board{On: on, Trains: trains, Jobs: jobs, HandedOver: testtrain.HandedOverAt(reports), Named: testtrain.OfProject(source, repos)}
}

// waiterTestSource reads the kinds of tests of a repo, nil when nobody plans tests here.
func waiterTestSource(cfg *config.Config, ses *mg.Session, rdb *redis.Client, log *zap.Logger) (testtrain.Source, error) {
	if !cfg.TestTrain.On || !mergesPRs(cfg) {
		return nil, nil //nolint:nilnil // no source is an answer
	}
	installs, err := newInstallations(ses, nil, log)
	if err != nil {
		return nil, fmt.Errorf("installations for the tests of the hand-out: %w", err)
	}
	app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		return nil, fmt.Errorf("github app client for the tests of the hand-out: %w", err)
	}
	keys, keysErr := cfg.Encrypt.Keyring()
	if keysErr != nil {
		log.Warn("GitHub token cache unavailable", zap.Error(keysErr))
	}
	return githubapp.TestKinds{App: app.WithTokenCache(rdb, keys, log)}, nil
}

// lostPlans lists what was asked for and is not planned, nil while the train is off.
func lostPlans(cfg *config.Config, ses *mg.Session) func(context.Context, time.Time) ([]testtrain.Plan, error) {
	if !cfg.TestTrain.On {
		return nil
	}
	return testtrain.NewPlans(ses).Lost
}

// registerTestLooker follows the trains to their end; review starts what waited for them.
func registerTestLooker(w worker.Worker, cfg *config.Config, ses *mg.Session, d *reactionDeps, tasks automerge.ServiceTasks, review func(context.Context, *testtrain.Train) error, log *zap.Logger) error {
	store, events := taskstore.NewMongoStorage(ses, log), eventstore.NewMongoStorage(ses)
	inbox, err := msgsvc.New(msgsvc.Config{Storage: msgstore.New(ses), Tasks: store, Logger: log.Named("agentmsg"), Sessions: events, Intervals: events})
	if err != nil {
		return fmt.Errorf("messages about tests: %w", err)
	}
	reports := taskstore.NewCommentMongoStorage(ses, log)
	machines := runnerstore.NewMongoStorage(ses)
	look := &testtrain.Looker{
		On:     cfg.TestTrain.On,
		Trains: testtrain.NewPlans(ses), Jobs: testtrain.NewStore(ses), Tasks: automerge.TestedTasks{ServiceTasks: tasks, Once: d.comments}, Review: review,
		NoTaker: noTestMachine(machines.FindActive),
		HandOver: func(ctx context.Context, taskID bson.ObjectID) (bson.ObjectID, error) {
			c, err := reports.LastHandOver(ctx, taskID)
			if err != nil || c == nil {
				return bson.NilObjectID, err
			}
			return c.ID, nil
		},
		Tell: func(ctx context.Context, person string, t *taskmodel.Task, id bson.ObjectID, text string) {
			inbox.TellAuthor(actor.WithOwner(ctx, person), t, id, text)
		},
		Link: func(j *testtrain.Job) string {
			return strings.TrimRight(cfg.App.BaseURL, "/") + "/test-jobs/" + j.ID.Hex()
		},
	}
	look.Register(w)
	return nil
}

// noTestMachine says why no machine of a person will run a test job; active lists the
// machines of the person in the context.
func noTestMachine(active func(context.Context) ([]*runnermodel.Runner, error)) func(context.Context, string) (string, error) {
	return func(ctx context.Context, person string) (string, error) {
		all, err := active(actor.WithOwner(ctx, person))
		if err != nil {
			return "", err
		}
		return testtrain.NoTaker(all, utc.Now()), nil
	}
}
