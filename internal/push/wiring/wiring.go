// Package wiring builds the push service for the hub and the waiter from the
// same configuration, so both agree on whether push is on.
package wiring

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/push/storage"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
)

// Build creates the push service and ensures its indexes. With no VAPID keys
// the service is built without a sender (Enabled() is false) and one line says
// so: the hub still serves the panel, which then explains why it is off.
func Build(ctx context.Context, ses *mg.Session, cfg config.PushConfig, log *zap.Logger) (*service.Service, error) {
	store := storage.NewMongoStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure push indexes: %w", err)
	}
	if !cfg.Enabled() {
		logctx.L(ctx, log).Info("web push off: PUSH_VAPID_PUBLIC_KEY, PUSH_VAPID_PRIVATE_KEY and PUSH_SUBJECT not set")
		return service.New(store, nil, "", log), nil
	}
	logctx.L(ctx, log).Info("web push on")
	return service.New(store, service.NewVAPID(cfg.PublicKey, cfg.PrivateKey, cfg.Subject), cfg.PublicKey, log), nil
}
