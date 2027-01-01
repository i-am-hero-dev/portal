package main

import (
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/mg"
)

func wireWebhookDelivery(w worker.Worker, cfg *config.Config, ses *mg.Session, rdb *redis.Client, pub event.Publisher, log *zap.Logger) {
	keys, err := cfg.Encrypt.Keyring()
	if err != nil {
		log.Warn("webhook delivery off", zap.Error(err))
		return
	}
	webhook.RegisterDelivery(w, webhook.NewStorage(ses), keys, settingscheck.Results{Redis: rdb}, pub, log.Named("webhook-delivery"))
}
