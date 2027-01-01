// Package apps — hub_domains_gtd.go wires GTD views and perspectives.
package apps

import (
	"context"
	"fmt"
	"github.com/redis/go-redis/v9"
	"iamhero.dev/internal/settingscheck"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/project"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/mg"
)

// wireGTD creates the GTD service on top of the task and project services.
func wireGTD(startupCtx context.Context, mongoSession *mg.Session, tasks task.Service, projects project.Service, log *zap.Logger) (*gtd.Service, error) {
	store := gtd.NewMongoStorage(mongoSession)
	if err := store.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure perspective indexes: %w", err)
	}
	holds := gtd.NewTagHoldMongoStorage(mongoSession)
	if err := holds.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure tag hold indexes: %w", err)
	}
	svc, err := gtd.New(tasks, projects, store, holds, log.Named("gtd"))
	if err != nil {
		return nil, fmt.Errorf("init gtd: %w", err)
	}
	return svc, nil
}

// wireWebhooks creates outbound/inbound webhooks. Without a valid
// ENCRYPTION_KEY keyring (dev setups) webhooks are disabled rather than failing
// startup, since signing secrets must be stored encrypted.
func wireWebhooks(startupCtx context.Context, mongoSession *mg.Session, rdb *redis.Client, keys *crypto.Keyring, in *inbox.Service, tc client.Client, queue string, log *zap.Logger) (*webhook.Service, error) {
	store := webhook.NewStorage(mongoSession)
	if err := store.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure webhook indexes: %w", err)
	}
	svc, err := webhook.New(store, keys, in, log.Named("webhook"))
	if err != nil {
		log.Warn("webhooks disabled", zap.Error(err))
		return nil, nil
	}
	// Tasks whose runs got secrets send ids only (HERO-267).
	svc.SetSecretRuns(runnerstore.NewRunStorage(mongoSession))
	if tc != nil {
		svc.SetDeliveryStarter(webhook.TemporalDelivery{Client: tc, Queue: queue})
		svc.WithTestResults(settingscheck.Results{Redis: rdb})
	}
	return svc, nil
}
