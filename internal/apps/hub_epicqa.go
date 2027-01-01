package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	epicqatemporal "iamhero.dev/internal/epicqa/temporal"
	epicqawire "iamhero.dev/internal/epicqa/wire"
	"iamhero.dev/internal/event"
	"iamhero.dev/pkg/mg"
)

// startEpicQAEvents marks the epics that an event may have made ready for a QA round, with
// a consumer group of its own on the event stream: the mark is written here, after the
// request that published the event has answered, and each event is handled by one hub.
// The waiter's events reach it on the same stream. Off unless EpicQA is on. It needs no
// Temporal: only the waiter asks for rounds, so a mark is kept while Temporal is down.
func startEpicQAEvents(app *fiber.App, rdb *redis.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) error {
	if !cfg.EpicQA.On || rdb == nil {
		return nil
	}
	sub, err := event.NewSubscriberFromNow(rdb, "iamhero-epicqa", log)
	if err != nil {
		return fmt.Errorf("subscribe to events for epic QA: %w", err)
	}
	router, err := event.NewRouter(event.RouterConfig{Subscriber: sub, Logger: log})
	if err == nil {
		events := epicqawire.Marks(ses, log)
		for _, topic := range epicqatemporal.Topics {
			router.Handle(topic, events.Handle)
		}
		err = router.Start(context.Background())
	}
	if err != nil {
		if closeErr := sub.Close(); closeErr != nil {
			log.Debug("close the subscriber for epic QA", zap.Error(closeErr))
		}
		return fmt.Errorf("start the events for epic QA: %w", err)
	}
	// The subscriber first: Stop waits for handlers that wait for it.
	onShutdown(app, log, phaseStopIntake, "epic QA events", func() error {
		closeErr := sub.Close()
		router.Stop()
		return closeErr
	})
	return nil
}
