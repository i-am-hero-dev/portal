package main

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	githubapp "iamhero.dev/internal/github"
	projectmodel "iamhero.dev/internal/project/model"
	projectstore "iamhero.dev/internal/project/storage"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

type gitProjects struct{ storage *projectstore.MongoStorage }

func (p gitProjects) GetByID(ctx context.Context, id string) (*projectmodel.Project, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, errx.NotFound("project not found")
	}
	return p.storage.FindByID(ctx, oid)
}

func registerRunnerGit(w worker.Worker, ses *mg.Session, projects *projectstore.MongoStorage, tasks *tasksvc.TaskService,
	app *githubapp.AppClient, log *zap.Logger) error {
	store := eventstore.NewMongoStorage(ses)
	routes, err := eventsvc.NewRouteService(eventsvc.RouteConfig{
		Storage: store, Sessions: store, Projects: gitProjects{projects}, Tasks: tasks, Logger: log,
	})
	if err != nil {
		return err
	}
	runs := runnersvc.NewDeliveryRuns(runnerstore.NewRunStorage(ses), tasks, tasks, routes,
		runnerstore.NewMongoStorage(ses), githubapp.RunnerDelivery{AppClient: app}, log)
	runs.SetTestJobs(testtrain.NewStore(ses))
	runnertemporal.RegisterGitOperations(w, runs)
	return nil
}
