// Package apps — hub_live.go wires the live-update stream (HERO-38): the SSE
// hub, the stream route and the domain-event feed that pushes into it.
package apps

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	tokensvc "iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/task"
)

// liveShutdownTimeout bounds how long shutdown waits for open streams.
const liveShutdownTimeout = 4 * time.Second // below the shutdown step timeout, so this one reports first

// newLiveHub creates the hub and closes its streams on shutdown. Without
// the hook an open EventSource would keep app.Shutdown waiting.
func newLiveHub(app *fiber.App, log *zap.Logger) *live.Hub {
	hub := live.NewHub(0, 0, log.Named("live"))
	onShutdown(app, log, phaseStopIntake, "live streams", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), liveShutdownTimeout)
		defer cancel()
		if err := hub.Close(ctx); err != nil {
			log.Warn("live streams did not close in time", zap.Error(err))
		}
		return nil
	})
	return hub
}

// startLiveFeed subscribes the hub to domain events. It reads without a
// consumer group: a group delivers each message to ONE consumer (right for
// webhooks and email, the "iamhero-hub" group), while every hub process must
// see every event to push it to its own browsers. Two hubs run side by side
// during each deploy. Events published by the waiter process arrive here
// through Redis the same way.
func startLiveFeed(app *fiber.App, rdb *redis.Client, hub *live.Hub, log *zap.Logger) error {
	sub, err := event.NewBroadcastSubscriber(rdb, log)
	if err != nil {
		return fmt.Errorf("create live subscriber: %w", err)
	}
	router, err := event.NewRouter(event.RouterConfig{Subscriber: sub, Logger: log})
	if err != nil {
		if closeErr := sub.Close(); closeErr != nil {
			log.Debug("close live subscriber after setup error", zap.Error(closeErr))
		}
		return fmt.Errorf("create live router: %w", err)
	}
	for _, topic := range live.Topics {
		router.Handle(topic, func(_ context.Context, evt *eventmodel.Event) error {
			hub.Handle(evt)
			return nil
		})
	}
	if err := router.Start(context.Background()); err != nil {
		if closeErr := sub.Close(); closeErr != nil {
			log.Debug("close live subscriber after start error", zap.Error(closeErr))
		}
		return fmt.Errorf("start live router: %w", err)
	}
	// Same order as the main router: close the subscriber first so Stop
	// does not wait on a handler blocked on the message channel.
	onShutdown(app, log, phaseStopIntake, "live event consumer", func() error {
		if closeErr := sub.Close(); closeErr != nil {
			log.Debug("live subscriber close error", zap.Error(closeErr))
		}
		router.Stop()
		return nil
	})
	return nil
}

// announceSettings makes the lists of the settings pages follow their changes.
func announceSettings(d *routeDeps) {
	push := func(list string) func(string) {
		return func(owner string) { d.liveHub.SettingsList(owner, list) }
	}
	if t, ok := d.tokenSvc.(*tokensvc.Service); ok {
		t.OnListChange(push(live.ListTokens))
	}
	d.sessions.svc.OnListChange(push(live.ListBrowsers))
	d.vaults.OnListChange(push(live.ListVaults))
	if d.webhookSvc != nil {
		d.webhookSvc.OnListChange(push(live.ListWebhooks))
	}
}

// wireLive creates the SSE hub and, when Redis Streams events are on,
// starts the feed that turns domain events into page signals. A feed error
// is not fatal: pages keep their slow fallback poll without it.
func wireLive(app *fiber.App, rdb *redis.Client, streams bool, log *zap.Logger) *live.Hub {
	h := newLiveHub(app, log)
	if streams {
		if err := startLiveFeed(app, rdb, h, log); err != nil {
			log.Warn("live feed disabled", zap.Error(err))
		}
	}
	return h
}

// taskVisibility is the area filter of the live stream: a task is visible
// when the task service's scoped lookup finds it, so an area-limited session
// never receives the id of a task outside its areas (HERO-264). Fails closed:
// any lookup error hides the event.
func taskVisibility(tasks task.Service) live.TaskVisibility {
	return func(ctx context.Context, id string) bool {
		_, err := tasks.GetByID(ctx, id)
		return err == nil
	}
}
