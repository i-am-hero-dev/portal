// Package model holds the reminder data structures.
package model

import (
	"crypto/sha256"
	"strconv"
	"strings"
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
	// ChannelWake tells the owner and the sessions that worked on the checked
	// task that a check task can go on. The system makes these from the task's
	// defer date; nobody lists, creates or deletes them by hand.
	ChannelWake = "wake"
)

// Run outcomes stored in LastStatus.
const (
	StatusSent = "sent"
	// SkippedPrefix starts every outcome in which nothing was sent or started.
	SkippedPrefix = "skipped: "
	// StatusSkippedDone: the task is closed (done or cancelled), or gone.
	StatusSkippedDone    = "skipped: task done"
	StatusSkippedDisable = "skipped: disabled"
	// StatusSkippedNoSession is a session message with no live session to
	// take it; it is not queued and not retried.
	StatusSkippedNoSession = "skipped: no live session"
	// StatusStarted is a session message that found no live session and
	// queued the start of one; the machine's name follows. The run of the
	// task says how the start went.
	StatusStarted = "start requested: on "
	// StatusMissed is a one-time reminder whose time passed while the
	// scheduler was down; sending it late would be worse than not at all.
	StatusMissed = "skipped: missed its time"
	// StatusSkippedWake: the task has another date now, or verifies nothing.
	StatusSkippedWake = "skipped: the task no longer waits for this date"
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
	// OwnerID (ChannelSession only) is the person whose session the message is
	// for: only they see, switch off or cancel it. "" = the tenant's person.
	OwnerID string `bson:"ownerID,omitempty" json:"-"`
	// StartIfNone: when no live session matches, a new Claude session is
	// started in Cwd on Machine with the message as its first prompt. Only a
	// signed-in person can ask for it (StartBy), and only once (At).
	StartIfNone bool   `bson:"startIfNone,omitempty" json:"startIfNone,omitempty"`
	StartBy     string `bson:"startBy,omitempty"     json:"-"`
	// ProjectOnly: only a session that works in the task's project, or holds
	// the task, may get the message (an agent scheduled it).
	ProjectOnly bool `bson:"projectOnly,omitempty" json:"-"`
	// Message is optional extra text; the task key and title are always sent.
	Message    string     `bson:"message,omitempty"   json:"message,omitempty"`
	Enabled    bool       `bson:"enabled"             json:"enabled"`
	CreatedAt  time.Time  `bson:"createdAt"           json:"createdAt"`
	LastRunAt  *time.Time `bson:"lastRunAt,omitempty" json:"lastRunAt,omitempty"`
	LastStatus string     `bson:"lastStatus,omitempty" json:"lastStatus,omitempty"`
	FailCount  int        `bson:"failCount"           json:"failCount"`
	// OwnerTold (ChannelWake) is set before the owner is told, so a retry does
	// not tell them twice.
	OwnerTold bool `bson:"ownerTold,omitempty" json:"-"`
}

// ScheduleID is the Temporal schedule ID for this reminder.
func ScheduleID(reminderID string) string { return "reminder-" + reminderID }

// OnceScheduleID is the Temporal workflow ID of a one-time reminder.
func OnceScheduleID(reminderID string) string { return "reminder-once-" + reminderID }

// WakeID is the id of a task's wake-up at that moment: planning it twice makes
// one reminder.
func WakeID(taskID bson.ObjectID, at time.Time) bson.ObjectID {
	return derivedID("wake", taskID.Hex(), strconv.FormatInt(at.UnixMilli(), 10))
}

// MessageID is the id of the reminder's message to one session: a retry finds
// the message instead of sending it again.
func (r *Reminder) MessageID(sessionID string) bson.ObjectID {
	return derivedID("wake-message", r.ID.Hex(), sessionID)
}

func derivedID(parts ...string) bson.ObjectID {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return bson.ObjectID(sum[:12])
}

// SeenBy reports whether that person may see and change the reminder: a session
// message is its person's own, any other reminder belongs to the shared task.
func (r *Reminder) SeenBy(person string) bool {
	if r.Channel != ChannelSession {
		return true
	}
	if r.OwnerID == "" {
		return r.TenantID == person
	}
	return r.OwnerID == person
}

// IsOneTime reports whether the reminder fires once, at At.
func (r *Reminder) IsOneTime() bool { return r.At != nil }

// Started reports whether the message started a session of its own; the run
// has the reminder's id.
func (r *Reminder) Started() bool { return strings.HasPrefix(r.LastStatus, StatusStarted) }
