// Package main — runs.go runs the agent run workflow (HERO-156): one
// workflow per run that ends runs whose machine went quiet. It has its own
// worker on queue runnertemporal.TaskQueue, in TEMPORAL_RUNS_NAMESPACE
// (falls back to the main namespace).
package main

import (
	"context"
	"fmt"

	tokenstore "iamhero.dev/internal/apitoken/storage"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	pushwiring "iamhero.dev/internal/push/wiring"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/temporalzap"
)

// startRunWorker starts the run worker and returns its stop function.
func startRunWorker(ctx context.Context, cfg *config.Config, mongoSession *mg.Session, pub runnertemporal.Publisher, claims runnertemporal.ClaimReleaser, log *zap.Logger) (func(), error) {
	runs := runnerstore.NewRunStorage(mongoSession)
	if err := runs.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure run indexes: %w", err)
	}
	c, err := client.Dial(client.Options{
		HostPort: cfg.Temporal.Host, Namespace: cfg.Temporal.RunsNS(), Logger: temporalzap.New(log),
	})
	if err != nil {
		return nil, fmt.Errorf("temporal client for runs namespace %s: %w", cfg.Temporal.RunsNS(), err)
	}
	w := worker.New(c, runnertemporal.TaskQueue, worker.Options{})
	(&runnertemporal.Workflow{}).Register(w)
	acts := runnertemporal.NewActivities(runs, tokenstore.NewMongoStorage(mongoSession))
	acts.SetPublisher(pub)
	acts.SetClaimReleaser(claims) // HERO-288 review: deadline-failed runs free their claims
	// "An agent is waiting for you" push (HERO-235); off without VAPID keys.
	pushSvc, err := pushwiring.Build(ctx, mongoSession, cfg.Push, log)
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("wire web push: %w", err)
	}
	if pushSvc.Enabled() {
		acts.SetWaitingNotifier(pushSvc)
	}
	acts.Register(w)
	if err := w.Start(); err != nil {
		c.Close()
		return nil, fmt.Errorf("start run worker: %w", err)
	}
	log.Info("run worker started", zap.String("namespace", cfg.Temporal.RunsNS()), zap.String("taskQueue", runnertemporal.TaskQueue))
	return func() { w.Stop(); c.Close() }, nil
}
