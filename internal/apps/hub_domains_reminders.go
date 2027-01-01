// Package apps — hub_domains_reminders.go wires task reminders.
package apps

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/reminder"
	remindersvc "iamhero.dev/internal/reminder/service"
	reminderstore "iamhero.dev/internal/reminder/storage"
	remindertemporal "iamhero.dev/internal/reminder/temporal"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// wireReminders creates the reminder service. Without Temporal the service
// still lists reminders but refuses to create them (ErrSchedulerOff).
// Schedules are reconciled in the background so startup is not delayed.
func wireReminders(
	startupCtx context.Context,
	mongoSession *mg.Session,
	cfg *config.Config,
	taskSvc *tasksvc.TaskService,
	authSvc auth.AuthService,
	plans remindersvc.PlanSource,
	temporalClient client.Client,
	notifier remindersvc.ChangeNotifier,
	log *zap.Logger,
) (reminder.Service, error) {
	store := reminderstore.NewMongoStorage(mongoSession)
	if err := store.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure reminder indexes: %w", err)
	}
	var scheduler reminder.Scheduler
	if temporalClient != nil {
		scheduler = remindertemporal.NewScheduler(temporalClient, cfg.Temporal.TaskQueue)
	}
	userEmail := func(ctx context.Context, userID string) (string, error) {
		u, err := authSvc.GetCurrentUser(ctx, userID)
		if err != nil {
			return "", err
		}
		return u.Email, nil
	}
	svc, err := remindersvc.New(store, taskSvc, scheduler, userEmail, log.Named("reminder"))
	if err != nil {
		return nil, fmt.Errorf("init reminder service: %w", err)
	}
	// Storage handle only: wireAgentEvents owns the agent_sessions indexes.
	svc.WithSessions(eventstore.NewMongoStorage(mongoSession)).WithNotifier(notifier)
	if cfg.Telegram.Enabled() {
		svc.WithTelegramChat(cfg.Telegram.ChatID).WithPlanSource(plans) // owner plan only (HERO-264)
	}
	var wakes *remindersvc.Wakes
	if scheduler != nil {
		// A storage handle only: the task domain owns its indexes.
		wakes = &remindersvc.Wakes{Reminders: store, Tasks: taskstore.NewMongoStorage(mongoSession, log), Scheduler: scheduler, Log: log.Named("wake")}
		taskSvc.SetWake(wakes.TaskChanged)
	}
	go func() { //nolint:gosec // background reconcile outlives the startup context by design
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := svc.Reconcile(ctx); err != nil {
			log.Warn("reminder reconcile failed", zap.Error(err))
		}
		if wakes != nil {
			if err := wakes.Reconcile(ctx); err != nil {
				log.Warn("wake-up reconcile failed", zap.Error(err))
			}
		}
	}()
	return svc, nil
}
