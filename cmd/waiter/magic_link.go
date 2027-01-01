package main

import (
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth/mailjob"
	"iamhero.dev/internal/auth/provider"
)

func wireMagicLinkMail(w worker.Worker, cfg *config.Config, cache *redis.Client, log *zap.Logger) {
	smtp := provider.NewSMTPSender(cfg.SMTP)
	if smtp == nil || !cfg.SMTP.MagicLinkEnabled {
		return
	}
	keys, err := cfg.Encrypt.Keyring()
	if err != nil {
		log.Warn("sign-in mail workflow unavailable: no keyring", zap.Error(err))
		return
	}
	mailjob.Register(w, cache, keys, smtp, log.Named("magic-link-mail"))
}
