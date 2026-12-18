// Package main — reminders.go registers the reminder workflow and activity.
package main

import (
	"fmt"

	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentmsg"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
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

// reminderTasks is the task storage as the reminders and the agent inbox
// (scheduled session messages) both read it.
type reminderTasks interface {
	task.Storage
	agentmsg.TaskReader
}

// wireReminderWorker registers reminder delivery. Emails are published as
// email.send.requested events; the hub's SMTP handler sends them, so the
// waiter needs no SMTP credentials.
func wireReminderWorker(w worker.Worker, cfg *config.Config, mongoSession *mg.Session, taskStorage reminderTasks, publisher *event.WatermillPublisher, log *zap.Logger) error {
	emails := auth.NewAsyncEmailSender(publisher, log)
	snd := sender.New(emails, cfg.App.BaseURL)
	if cfg.Telegram.BotToken != "" {
		snd.WithTelegram(telegram.New(cfg.Telegram.BotToken))
		log.Info("telegram reminders enabled")
	}
	acts := remindertemporal.NewActivities(
		reminderstore.NewMongoStorage(mongoSession), taskStorage, snd, log,
	)
	// Scheduled messages to Claude Code sessions: the same queue as the
	// Sessions page, written by the agent inbox service. Storage handles
	// only; the hub owns the collections' indexes.
	sessions := eventstore.NewMongoStorage(mongoSession)
	inbox, err := agentmsgsvc.New(agentmsgsvc.Config{
		Storage: agentmsgstore.New(mongoSession), Tasks: taskStorage, Logger: log.Named("agentmsg"), Sessions: sessions,
	})
	if err != nil {
		return fmt.Errorf("init agent inbox for scheduled messages: %w", err)
	}
	acts.WithSessions(sessions, inbox).WithPublisher(publisher)
	acts.Register(w)
	log.Info("reminder worker registered")
	return nil
}
