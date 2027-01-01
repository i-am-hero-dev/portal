// Package apps — hub_domains.go contains domain service initialization helpers
// for Temporal, task comments, and billing. These
// functions are called from NewHub to keep the main wiring function concise.
package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	billingsvc "iamhero.dev/internal/billing/service"
	billingstore "iamhero.dev/internal/billing/storage"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/temporaltrace"
	"iamhero.dev/pkg/temporalzap"
)

// wireTemporalClient dials the Temporal server used by agent planning and
// plan review. Temporal is optional for the hub: when the dial fails, the
// planning features are disabled instead of blocking startup.
func wireTemporalClient(app *fiber.App, cfg *config.Config, log *zap.Logger) client.Client {
	tc, err := client.Dial(client.Options{
		HostPort:           cfg.Temporal.Host,
		Namespace:          cfg.Temporal.Namespace,
		Logger:             temporalzap.New(log),
		ContextPropagators: temporaltrace.ClientPropagators(),
	})
	if err != nil {
		log.Warn("temporal client unavailable — planning disabled", zap.Error(err))
		return nil
	}
	onShutdown(app, log, phaseClients, "temporal client", func() error {
		tc.Close()
		return nil
	})
	return tc
}

// wireCommentService creates the comment storage and service.
func wireCommentService(
	startupCtx context.Context,
	mongoSession *mg.Session,
	taskStorage task.Storage,
	publisher event.Publisher,
	inbox task.Watcher,
	log *zap.Logger,
) (*tasksvc.CommentServiceImpl, error) {
	commentStorage := taskstore.NewCommentMongoStorage(mongoSession, log)
	if err := commentStorage.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure comment indexes: %w", err)
	}
	svc, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: commentStorage, TaskStorage: taskStorage,
		Publisher: publisher, Logger: log, Watcher: inbox,
	})
	if err != nil {
		return nil, fmt.Errorf("init comment service: %w", err)
	}
	return svc, nil
}

// wireBilling initializes the billing storage and service.
func wireBilling(
	startupCtx context.Context,
	mongoSession *mg.Session,
	projStorage *projectstore.MongoStorage,
	publisher event.Publisher,
	log *zap.Logger,
) (*billingsvc.BillingService, error) {
	billStorage := billingstore.NewMongoStorage(mongoSession, log)
	if err := billStorage.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure billing indexes: %w", err)
	}
	owners, err := tenantservice.New(tenantstorage.New(mongoSession)) // a shared tenant is on its owner's plan
	if err != nil {
		return nil, fmt.Errorf("init tenants for billing: %w", err)
	}
	svc, err := billingsvc.New(billingsvc.Config{
		Storage:        billStorage,
		ProjectStorage: projStorage,
		Logger:         log,
		Publisher:      publisher,
		Owners:         owners,
	})
	if err != nil {
		return nil, fmt.Errorf("init billing service: %w", err)
	}
	return svc, nil
}
