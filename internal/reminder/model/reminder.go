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
	// ChannelSession writes the message into a running Claude Code session
	// (the same queue as the Sessions page and send_session_message).
	ChannelSession = "session"
)

// Run outcomes stored in LastStatus.
const (
	StatusSent = "sent"
	// StatusSkippedDone: the task is closed (done or cancelled), or gone.
	StatusSkippedDone    = "skipped: task done"
	StatusSkippedDisable = "skipped: disabled"
	// StatusSkippedNoSession is a session message with no live session to
	// take it; it is not queued and not retried.
	StatusSkippedNoSession = "skipped: no live session"
	// StatusMissed is a one-time reminder whose time passed while the
	// scheduler was down; sending it late would be worse than not at all.
	StatusMissed = "skipped: missed its time"
)

// Reminder is a recurring notification about a task.
type Reminder struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID string        `bson:"tenantID"      json:"-"`
	TaskID   bson.ObjectID `bson:"taskID"        json:"taskID"`
	// Cron is a standard 5-field expression evaluated in UTC. Empty for a
	// one-time reminder (At is set instead).
	Cron    string `bson:"cron"    json:"cron"`
	Channel string `bson:"channel" json:"channel"`
	Target  string `bson:"target"  json:"target"`
	// At is the single moment (UTC) a one-time reminder fires; the reminder
	// is disabled after it ran. Exactly one of Cron and At is set.
	At *time.Time `bson:"at,omitempty" json:"at,omitempty"`
	// Session selector (ChannelSession only). At fire time the target is
	// looked up by SessionID, then by SessionName, then by Cwd+Machine among
	// the sessions that have a live channel, because a session id changes
	// when Claude Code is restarted.
	SessionID   string `bson:"sessionID,omitempty"   json:"sessionID,omitempty"`
	SessionName string `bson:"sessionName,omitempty" json:"sessionName,omitempty"`
	Cwd         string `bson:"cwd,omitempty"         json:"cwd,omitempty"`
	Machine     string `bson:"machine,omitempty"     json:"machine,omitempty"`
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

// OnceScheduleID is the Temporal workflow ID of a one-time reminder.
func OnceScheduleID(reminderID string) string { return "reminder-once-" + reminderID }

// IsOneTime reports whether the reminder fires once, at At.
func (r *Reminder) IsOneTime() bool { return r.At != nil }
