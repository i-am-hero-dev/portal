package main

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/mergeclose"
	keptstore "iamhero.dev/internal/mergeclose/storage"
	walsvc "iamhero.dev/internal/wal/service"
	walstore "iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/mg"
)

// everyProject: the waiter writes for iamhero itself, about tasks it has read.
type everyProject struct{}

func (everyProject) Check(context.Context, string) error { return nil }

// wireMergeSweep registers the daily look at tasks that are merged, deployed and open.
func wireMergeSweep(w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, d *closeDeps, log *zap.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()
	store := walstore.New(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err // without them a repeated note would be a second entry
	}
	notes, err := walsvc.New(walsvc.Config{Storage: store, Projects: everyProject{}, Publisher: d.pub, Logger: log})
	if err != nil {
		return fmt.Errorf("the WAL for the daily look at merged tasks: %w", err)
	}
	mergeclose.RegisterSweep(w, &mergeclose.Sweep{Tasks: d.taskStorage, Records: d.records, Kept: keptstore.NewKept(ses), Notes: notes})
	if err = mergeclose.EnsureSweep(ctx, tc, cfg.Temporal.TaskQueue); err != nil {
		log.Warn("daily look at merged tasks unavailable", zap.Error(err))
	}
	return nil
}
