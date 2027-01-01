// Package apps — hub_events.go wires the Watermill event router that subscribes
// to domain events and dispatches them to registered handlers. The router starts
// whenever Watermill (Redis Streams) is available, regardless of which optional
// services (email, etc.) are configured.
package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	authevent "iamhero.dev/internal/auth/event"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/webhook"
)

// eventHandlerRegistration pairs a topic name with the handler function to invoke.
type eventHandlerRegistration struct {
	topic   string
	handler event.HandlerFunc
}

// eventRouterDeps holds the dependencies needed to wire event handlers.
type eventRouterDeps struct {
	App   *fiber.App
	Redis *redis.Client
	// EmailSender sends the requested mails; nil: each is only logged as not sent.
	EmailSender auth.EmailSender
	// Webhooks delivers task events to user subscriptions (optional).
	Webhooks *webhook.Service
	Logger   *zap.Logger
}

// startEventRouter collects available event handlers and starts the router.
// It logs warnings for individual handler failures but does not block startup.
func startEventRouter(deps *eventRouterDeps) {
	log := deps.Logger
	var handlers []eventHandlerRegistration

	if deps.EmailSender == nil {
		handlers = append(handlers, eventHandlerRegistration{
			topic:   "email.send.requested",
			handler: authevent.LogNotSent(log),
		})
	} else {
		emailHandler, err := authevent.NewEmailHandler(authevent.EmailHandlerConfig{
			Sender: deps.EmailSender,
			Logger: log,
		})
		if err != nil {
			log.Warn("email event handler creation failed", zap.Error(err))
		} else {
			handlers = append(handlers, eventHandlerRegistration{
				topic:   "email.send.requested",
				handler: emailHandler.HandleSendRequested,
			})
		}
	}

	if deps.Webhooks != nil {
		for _, topic := range webhook.KnownEvents {
			handlers = append(handlers, eventHandlerRegistration{topic: topic, handler: deps.Webhooks.Dispatch})
		}
	}

	if routerErr := wireEventRouter(deps.App, deps.Redis, handlers, log); routerErr != nil {
		log.Warn("event router setup failed", zap.Error(routerErr))
	}
}

// wireEventRouter sets up the Watermill event subscriber and router, registering
// all provided handler functions. Returns an error if infrastructure setup fails.
//
// TODO: accept a context parameter (e.g. from app lifecycle) so that
// router.Start uses a cancellable context instead of context.Background().
func wireEventRouter(app *fiber.App, rdb *redis.Client, handlers []eventHandlerRegistration, log *zap.Logger) error {
	subscriber, err := event.NewWatermillSubscriber(rdb, "iamhero-hub", log)
	if err != nil {
		return fmt.Errorf("create event subscriber: %w", err)
	}

	router, err := event.NewRouter(event.RouterConfig{
		Subscriber: subscriber,
		Logger:     log,
	})
	if err != nil {
		if closeErr := subscriber.Close(); closeErr != nil {
			log.Debug("failed to close subscriber during error cleanup", zap.Error(closeErr))
		}
		return fmt.Errorf("create event router: %w", err)
	}

	for _, h := range handlers {
		router.Handle(h.topic, h.handler)
	}

	if err := router.Start(context.Background()); err != nil {
		if closeErr := subscriber.Close(); closeErr != nil {
			log.Debug("failed to close subscriber during error cleanup", zap.Error(closeErr))
		}
		return fmt.Errorf("start event router: %w", err)
	}

	log.Info("event router started", zap.Int("handlers", len(handlers)))
	// Close the subscriber BEFORE stopping the router to avoid a shutdown deadlock:
	// the router's Stop() waits for handlers to finish, but handlers may be blocked
	// waiting on the subscriber's message channel, which never drains if still open.
	onShutdown(app, log, phaseStopIntake, "event consumer", func() error {
		if closeErr := subscriber.Close(); closeErr != nil {
			log.Debug("subscriber close error", zap.Error(closeErr))
		}
		router.Stop()
		return nil
	})
	return nil
}

// maybeStartEventRouter starts the event router if the Watermill publisher is
// available. smtpSender is nil when SMTP is not configured. Extracted from
// NewHub to keep hub.go under 255 lines.
func maybeStartEventRouter(
	app *fiber.App,
	rdb *redis.Client,
	smtpSender *provider.SMTPSender,
	webhooks *webhook.Service,
	wmPublisher *event.WatermillPublisher,
	log *zap.Logger,
) {
	if wmPublisher == nil {
		return
	}
	deps := &eventRouterDeps{App: app, Redis: rdb, Webhooks: webhooks, Logger: log}
	// Only a real sender: a nil pointer in the interface would not be nil.
	if smtpSender != nil {
		deps.EmailSender = smtpSender
	}
	startEventRouter(deps)
}
