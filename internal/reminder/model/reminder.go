// Package model holds the reminder data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Channels a reminder can be delivered on.
const (
	ChannelEmail   = "email"
	ChannelWebhook = "webhook"
	// ChannelTelegram sends to the owner's Telegram chat (TELEGRAM_CHAT_ID).
	ChannelTelegram = "telegram"
)

// Run outcomes stored in LastStatus.
const (
	StatusSent           = "sent"
	StatusSkippedDone    = "skipped: task done"
	StatusSkippedDisable = "skipped: disabled"
)

// Reminder is a recurring notification about a task.
type Reminder struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID string        `bson:"tenantID"      json:"-"`
	TaskID   bson.ObjectID `bson:"taskID"        json:"taskID"`
	// Cron is a standard 5-field expression evaluated in UTC.
	Cron    string `bson:"cron"    json:"cron"`
	Channel string `bson:"channel" json:"channel"`
	Target  string `bson:"target"  json:"target"`
	// Message is optional extra text; the task key and title are always sent.
	Message    string     `bson:"message,omitempty"   json:"message,omitempty"`
	Enabled    bool       `bson:"enabled"             json:"enabled"`
	CreatedAt  time.Time  `bson:"createdAt"           json:"createdAt"`
	LastRunAt  *time.Time `bson:"lastRunAt,omitempty" json:"lastRunAt,omitempty"`
	LastStatus string     `bson:"lastStatus,omitempty" json:"lastStatus,omitempty"`
	FailCount  int        `bson:"failCount"           json:"failCount"`
}

// ScheduleID is the Temporal schedule ID for this reminder.
func ScheduleID(reminderID string) string { return "reminder-" + reminderID }
