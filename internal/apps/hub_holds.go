package apps

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	deliverysvc "iamhero.dev/internal/delivery/service"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/mergeclose"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/internal/task/holdtimer"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

// holdTopics are the events after which a task may go on hold or go on.
var holdTopics = []string{
	"task.created", "task.updated", "task.completed", "task.deleted",
	"task.comment.created", "task.comment.deleted",
	tasksvc.ReviewMarked, tasksvc.ProjectDeleted, live.DeliveryChangedTopic, holdtimer.Topic,
}

// holdDeps is what the moves to hold and back need.
type holdDeps struct {
	Tasks    *tasksvc.TaskService
	Comments *tasksvc.CommentServiceImpl
	Commits  *deliverysvc.Service
	Redis    *redis.Client
	Temporal client.Client // nil: a hold ends by date at the next start or change
	Queue    string
	Merges   bool // the waiter closes merged tasks, see mergesPRs
	Bus      bool // events are published to Redis
	Logger   *zap.Logger
	Mongo    *mg.Session
}

// wireHolds tells the tasks what the deliveries know, and moves tasks to
// hold and back: in the request that changes a task,
// after the events of other changes, by a timer when a date comes, and at start
// for what happened while the hub was down.
func wireHolds(app *fiber.App, d *holdDeps) error {
	d.Comments.SetCommitStates(d.Commits) // what waits for a deploy
	d.Tasks.SetHolds(d.Comments)
	d.Tasks.SetSentBacks(orchstore.NewEvents(d.Mongo)) // before the first hold ends below
	d.Tasks.SetOpenPulls(d.Commits)
	d.Commits.SetWentLive(d.Tasks.ProdChecksLive)
	if d.Temporal != nil {
		d.Tasks.SetHoldTimer(&holdtimer.Starter{TC: d.Temporal, Queue: d.Queue})
	}
	if d.Merges { // before the first hold ends below
		d.Tasks.SetHoldEnded((&mergeclose.Starter{TC: d.Temporal, Queue: d.Queue}).Look)
	}
	if d.Bus {
		if err := startHoldEvents(app, d); err != nil {
			return err
		}
	}
	go func() { //nolint:gosec // outlives the startup context by design
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := d.Tasks.SettleHolds(ctx); err != nil {
			d.Logger.Warn("tasks on hold not settled at start", zap.Error(err))
		}
	}()
	return nil
}

// startHoldEvents: what was published before its first start is settled by SettleHolds.
func startHoldEvents(app *fiber.App, d *holdDeps) error {
	return startEvents(app, d.Redis, "holds", holdTopics, d.Tasks.OnHoldEvent, d.Logger)
}

// startEvents gives the events of topics to handle, with a consumer group of its own: a
// slow mail or webhook does not delay it, and each event is handled by one hub. It begins
// with what is published after its first start.
func startEvents(app *fiber.App, rdb *redis.Client, name string, topics []string, handle event.HandlerFunc, log *zap.Logger) error {
	sub, err := event.NewSubscriberFromNow(rdb, "iamhero-"+name, log)
	if err != nil {
		return fmt.Errorf("subscribe to events for %s: %w", name, err)
	}
	router, err := event.NewRouter(event.RouterConfig{Subscriber: sub, Logger: log})
	if err == nil {
		for _, topic := range topics {
			router.Handle(topic, handle)
		}
		err = router.Start(context.Background())
	}
	if err != nil {
		if closeErr := sub.Close(); closeErr != nil {
			log.Debug("close the subscriber for "+name, zap.Error(closeErr))
		}
		return fmt.Errorf("start the events for %s: %w", name, err)
	}
	// The subscriber first: Stop waits for handlers that wait for it.
	onShutdown(app, log, phaseStopIntake, name+" events", func() error {
		closeErr := sub.Close()
		router.Stop()
		return closeErr
	})
	return nil
}
