// Package apps — hub_init.go contains startup helpers extracted from hub.go
// to keep the main NewHub function under 255 lines.
package apps

import (
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
)

// newPublisher creates the event publisher (Watermill when available, noop
// fallback) and registers a shutdown hook for the Watermill publisher.
// Returns both the publisher interface and the underlying WatermillPublisher
// (nil when Watermill is unavailable) so callers can pass the concrete type
// to the event router.
func newPublisher(app *fiber.App, rdb *redis.Client, log *zap.Logger) (event.Publisher, *event.WatermillPublisher) {
	wmPublisher, wmErr := event.NewWatermillPublisher(rdb, log)
	if wmErr != nil {
		log.Warn("watermill publisher unavailable, using noop publisher", zap.Error(wmErr))
		return event.NewNoopPublisher(log), nil
	}
	onShutdown(app, log, phaseClients, "event publisher", func() error {
		log.Info("closing watermill publisher")
		return wmPublisher.Close()
	})
	return wmPublisher, wmPublisher
}
