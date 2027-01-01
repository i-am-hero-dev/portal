package main

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	deliverystore "iamhero.dev/internal/delivery/storage"
	githubapp "iamhero.dev/internal/github"
	taskstore "iamhero.dev/internal/task/storage"
	tiersvc "iamhero.dev/internal/tasktier/service"
	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/pkg/mg"
)

// registerTierLabels has the waiter label pull requests, also after its own tier writes.
func registerTierLabels(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, app *githubapp.AppClient, tiers *tiersvc.Service,
	log *zap.Logger,
) {
	log = log.Named("tierlabel")
	starter := &tierlabel.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}
	tierlabel.Register(w, &tierlabel.Activity{
		Looks: starter,
		Tasks: taskstore.NewMongoStorage(ses, log), Tiers: tiers, Records: deliverystore.New(ses),
		GitHub: githubapp.TierLabelAPI{App: app}, Log: log,
	})
	tiers.OnChanged(starter.Told(log))
	sweep := &tierlabel.Sweep{Records: deliverystore.New(ses), Tasks: taskstore.NewMongoStorage(ses, log), Looks: starter}
	sweep.Register(w)
	if err := tierlabel.EnsureSweep(ctx, tc, cfg.Temporal.TaskQueue); err != nil {
		log.Warn("regular look at the tier labels unavailable", zap.Error(err))
	}
}
