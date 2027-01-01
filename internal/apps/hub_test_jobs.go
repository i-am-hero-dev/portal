package apps

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/apps/config"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/remerge"
	"iamhero.dev/internal/rulescheck"
	rulesstore "iamhero.dev/internal/rulescheck/storage"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/tags"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/mg"
)

// wireTestJobs lets machines take test jobs, none unless on. stopping ends their waiting requests, ended
// is told of each result.
func wireTestJobs(ctx context.Context, ses *mg.Session, h *runnerhandlers.Handler, runs *runnersvc.Runs, on bool, stopping <-chan struct{}, ended func(context.Context, *testtrain.Job) error, log *zap.Logger) error {
	store := testtrain.NewStore(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	runs.SetTestJobs(store)
	h.SetTestJobs(&testtrain.Service{Store: store, On: on, Every: 2 * time.Second, Stopping: stopping, Ended: ended, Log: log.Named("tests")})
	if err := wireRulesChecks(ctx, ses, h, stopping); err != nil {
		return err
	}
	return wireResolutions(ctx, ses, h, runs, stopping)
}

// wireRulesChecks lets machines that take test jobs take code-rules checks too. The switch
// of the test train does not pause them.
func wireRulesChecks(ctx context.Context, ses *mg.Session, h *runnerhandlers.Handler, stopping <-chan struct{}) error {
	store := rulesstore.New(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	h.SetRulesJobs(&rulescheck.Service{Jobs: store, Every: 2 * time.Second, Stopping: stopping})
	return nil
}

// handOverPlanner has a hand-over planned, nil without what plans it.
func handOverPlanner(ses *mg.Session, tc client.Client, cfg *config.Config) func(context.Context, bson.ObjectID) error {
	if !refreshRuns(tc, cfg) {
		return nil
	}
	return (&reaction.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue, Ask: testtrain.Asker(ses, cfg.TestTrain.On)}).HandedOver
}

// newTestBoard reads the tests of tasks. Without the GitHub App nobody plans tests, so no
// project names any. ask may be nil.
func newTestBoard(ses *mg.Session, on bool, app runnersvc.AppGitHub, routes *eventsvc.RouteService, ask func(context.Context, bson.ObjectID) error, log *zap.Logger) *testtrain.Board {
	return testBoard(testtrain.NewPlans(ses), testtrain.NewStore(ses), taskstore.NewCommentMongoStorage(ses, log), on, app, routes, ask)
}

// testBoard is newTestBoard over what it reads.
func testBoard(trains testtrain.PlanReader, jobs *testtrain.Store, reports testtrain.HandOvers, on bool, app runnersvc.AppGitHub, routes *eventsvc.RouteService, ask func(context.Context, bson.ObjectID) error) *testtrain.Board {
	return &testtrain.Board{On: on, Trains: trains, Jobs: jobs, Ask: ask, HandedOver: testtrain.HandedOverAt(reports),
		Named: testtrain.OfProject(testSource(app), func(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
			return tags.ProjectRepos(ctx, routes, projectID.Hex())
		})}
}

// testSource reads the kinds of tests through the GitHub App, nil without it.
func testSource(app runnersvc.AppGitHub) testtrain.Source {
	if gh, ok := app.(githubapp.RunnerDelivery); ok {
		return githubapp.TestKinds{App: gh.AppClient}
	}
	return nil
}

// trainWaker has the trains that wait for a job look at it at once, nil without Temporal.
func trainWaker(ses *mg.Session, tc client.Client, cfg *config.Config) func(context.Context, *testtrain.Job) error {
	if tc == nil {
		return nil
	}
	trains, follow := testtrain.NewPlans(ses), &testtrain.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}
	return func(ctx context.Context, j *testtrain.Job) error {
		all, err := trains.Waiting(ctx, j)
		for i := range all {
			err = errors.Join(err, follow.Wake(ctx, &all[i]))
		}
		return err
	}
}

// wireResolutions lets the machines of a task's owner make the merge patches that the
// waiter asks for, and read the repo for it.
func wireResolutions(ctx context.Context, ses *mg.Session, h *runnerhandlers.Handler, runs *runnersvc.Runs, stopping <-chan struct{}) error {
	store := remerge.NewStore(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	runs.SetResolutions(store)
	h.SetResolutions(&remerge.Service{Jobs: store, Every: time.Second, Stopping: stopping})
	return nil
}
