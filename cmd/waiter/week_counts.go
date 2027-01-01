// Package main — week_counts.go registers the weekly counts of runner-hosted
// sessions: every five minutes they are counted and stored, and the Sessions
// page reads the stored rows.
package main

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	"iamhero.dev/pkg/mg"
)

func wireWeekCounts(ctx context.Context, w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, log *zap.Logger) error {
	store := runnerstore.NewWeekCountStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	runnertemporal.RegisterWeekCounts(w, runnersvc.NewWeekCounts(store))
	if err := runnertemporal.EnsureWeekCountsSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	log.Info("runner session week counts registered")
	return nil
}
