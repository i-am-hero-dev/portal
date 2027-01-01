// Package main — leaving.go cleans up after a person who left a shared tenant
// or was removed from it.
package main

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tenants/leave"
	leavewiring "iamhero.dev/internal/tenants/leave/wiring"
	"iamhero.dev/pkg/mg"
)

// wireLeaving registers the cleanup and the sweep that starts a missed one.
// runs is the client of the runs namespace.
func wireLeaving(ctx context.Context, w worker.Worker, c, runs client.Client, cfg *config.Config, ses *mg.Session, tasks *taskstore.MongoStorage, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) error {
	cleaner, err := leavewiring.Build(ses, runnertemporal.NewClient(runs), tasks, projects, pub, log.Named("leaving"))
	if err != nil {
		return err
	}
	leave.Register(w, cleaner, leave.NewStarter(c, cfg.Temporal.TaskQueue))
	return leave.EnsureSchedule(ctx, c, cfg.Temporal.TaskQueue)
}
