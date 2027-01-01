// Package main — pace.go registers the count of the projects' pace: every night, and
// after a deploy or a rollback that the hub was told of. Pages read the stored rows.
package main

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	deliverystore "iamhero.dev/internal/delivery/storage"
	pacesvc "iamhero.dev/internal/pace/service"
	pacestore "iamhero.dev/internal/pace/storage"
	pacetemporal "iamhero.dev/internal/pace/temporal"
	projectstore "iamhero.dev/internal/project/storage"
	releasestore "iamhero.dev/internal/release/storage"
	"iamhero.dev/pkg/mg"
)

func wirePace(ctx context.Context, w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, projects *projectstore.MongoStorage, log *zap.Logger) error {
	store := pacestore.New(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	counter, err := pacesvc.New(pacesvc.Config{Tasks: store, Deliveries: deliverystore.New(ses), Rollbacks: releasestore.NewMarks(ses), Store: store})
	if err != nil {
		return err
	}
	pacetemporal.Register(w, &pacetemporal.Activity{Projects: projects, Counter: counter, Start: pacetemporal.NewStarter(c, cfg.Temporal.TaskQueue).Start})
	if err := pacetemporal.EnsureSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	log.Info("pace of the projects registered")
	return nil
}
