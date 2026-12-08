// Package main — reminders.go registers the reminder workflow and activity.
package main

import (
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/reminder/sender"
	reminderstore "iamhero.dev/internal/reminder/storage"
	remindertemporal "iamhero.dev/internal/reminder/temporal"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/telegram"
)

// wireReminderWorker registers reminder delivery. Emails are published as
// email.send.requested events; the hub's SMTP handler sends them, so the
// waiter needs no SMTP credentials.
func wireReminderWorker(w worker.Worker, cfg *config.Config, mongoSession *mg.Session, taskStorage task.Storage, publisher *event.WatermillPublisher, log *zap.Logger) {
	emails := auth.NewAsyncEmailSender(publisher, log)
	snd := sender.New(emails, cfg.App.BaseURL)
	if cfg.Telegram.BotToken != "" {
		snd.WithTelegram(telegram.New(cfg.Telegram.BotToken))
		log.Info("telegram reminders enabled")
	}
	acts := remindertemporal.NewActivities(
		reminderstore.NewMongoStorage(mongoSession), taskStorage, snd, log,
	)
	acts.Register(w)
	log.Info("reminder worker registered")
}
