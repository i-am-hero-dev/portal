package main

import (
	"context"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/push/testjob"
	pushwiring "iamhero.dev/internal/push/wiring"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/mg"
)

func wirePushTest(ctx context.Context, w worker.Worker, cfg *config.Config, ses *mg.Session, rdb *redis.Client, pub event.Publisher, log *zap.Logger) error {
	svc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return err
	}
	if svc.Enabled() {
		testjob.Register(w, svc, pub, settingscheck.Results{Redis: rdb})
	}
	return nil
}
