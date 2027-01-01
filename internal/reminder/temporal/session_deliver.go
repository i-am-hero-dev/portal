package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sessionpick"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// SchedulerSender is the name messages from a scheduled reminder carry, so
// the receiving agent can tell them from ones the owner typed.
const SchedulerSender = "iamhero scheduler"

// maxLateness is how long after its time a one-time message may still be
// sent. It only matters when the scheduler was down at the set time (a dev
// Temporal loses its timers): "run tonight's job" arriving next morning is
// worse than a visible "missed".
const maxLateness = 10 * time.Minute

// SessionDirectory lists the tenant's recent sessions (agent event storage).
type SessionDirectory interface {
	RecentSessions(ctx context.Context, since time.Time, limit int) ([]eventmodel.Session, error)
	// ListRoutes returns the rules that say which project a session works in.
	ListRoutes(ctx context.Context) ([]eventmodel.Route, error)
}

// SessionSender queues a direct message for a session (agentmsg service).
type SessionSender interface {
	SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error)
}

// WithSessions turns on delivery to sessions. Without it a session reminder
// is recorded as failed (nothing can be sent) rather than silently dropped.
func (a *Activities) WithSessions(dir SessionDirectory, snd SessionSender) *Activities {
	a.sessions, a.sessionSender = dir, snd
	return a
}

// Publisher announces domain events (the Redis event stream).
type Publisher interface {
	Publish(ctx context.Context, e *evmodel.Event) error
}

// WithPublisher makes a session reminder's outcome reach open task pages: the
// hub turns the event into a task-changed push, so the Scheduled messages
// card shows "sent" without a reload. A lost event only delays the card.
func (a *Activities) WithPublisher(p Publisher) *Activities {
	a.pub = p
	return a
}

func (a *Activities) announce(ctx context.Context, r *model.Reminder) {
	if a.pub == nil {
		return
	}
	e, err := evmodel.NewEvent(live.ReminderChangedTopic, r.TenantID, "reminder-workflow", map[string]string{"taskID": r.TaskID.Hex()})
	if err == nil {
		err = a.pub.Publish(ctx, e)
	}
	if err != nil {
		logctx.L(ctx, a.log).Warn("announce session reminder run", zap.String("reminderID", r.ID.Hex()), zap.Error(err))
	}
}

// WithClock replaces the time source (tests).
func (a *Activities) WithClock(now func() time.Time) *Activities {
	a.now = now
	return a
}

// deliverSession sends one scheduled message to the session the reminder's
// selector resolves to right now. No live session = a new one is started when
// the message asks for it (session_start.go), else skipped, never queued and
// never retried (a message that waits for a session that may come back
// next week would surprise the owner). A one-time reminder is switched off
// whatever the outcome.
func (a *Activities) deliverSession(ctx context.Context, r *model.Reminder, t *taskmodel.Task, now time.Time) error {
	if r.IsOneTime() && now.Sub(*r.At) > maxLateness {
		return a.finish(ctx, r, now, model.StatusMissed)
	}
	if a.sessions == nil || a.sessionSender == nil {
		return a.record(ctx, r, now, "failed: session delivery is not configured", true)
	}
	ctx = actor.WithOwner(ctx, r.OwnerID) // their sessions, not another member's
	if done, err := a.alreadyStarted(ctx, r, now); done || err != nil {
		return err
	}
	list, err := a.sessions.RecentSessions(ctx, now.Add(-agentevent.RecentSessionsWindow), agentevent.MaxRecentSessions)
	if err != nil {
		return fmt.Errorf("list sessions for reminder: %w", err)
	}
	if r.ProjectOnly {
		// Checked now, not only when it was scheduled: the lookup below can
		// land on another session with the same name or folder.
		if list, err = a.inProject(ctx, list, t); err != nil {
			return err
		}
	}
	pick := sessionpick.Pick(list, sessionpick.Selector{
		SessionID: r.SessionID, Name: r.SessionName, Cwd: r.Cwd, Machine: r.Machine,
	}, now)
	if pick.Session == nil {
		return a.noSession(ctx, r, t, now, triedDetail(pick.Tried))
	}
	if _, err := a.sessionSender.SendToSession(ctx, pick.Session.SessionID, sessionText(t, r.Message), SchedulerSender); err != nil {
		var dom *errx.Error
		// The channel dropped (conflict) or the session vanished (not found)
		// between the lookup and the send: same as no live session, not an
		// error worth retrying.
		if errors.As(err, &dom) && (dom.Kind() == errx.KindConflict || dom.Kind() == errx.KindNotFound) {
			return a.noSession(ctx, r, t, now, "channel closed")
		}
		return fmt.Errorf("send scheduled message: %w", err)
	}
	logctx.L(ctx, a.log).Info("session message sent", zap.String("reminderID", r.ID.Hex()), zap.String("task", t.Key),
		zap.String("session", pick.Session.SessionID), zap.String("found", pick.Step))
	// The text is already in the session's queue and cannot be taken back.
	// If only the bookkeeping fails, returning the error would make Temporal
	// retry the activity and send the same message again. Log it instead: the
	// worst case is a one-time reminder still showing as pending.
	// The status names the session that got it: by name or folder it can be
	// another session than the one the reminder was made from.
	status := fmt.Sprintf("%s to %s (by %s)", model.StatusSent, shortID(pick.Session.SessionID), pick.Step)
	if err := a.finish(ctx, r, now, status); err != nil {
		logctx.L(ctx, a.log).Error("session message sent but its result was not recorded", zap.String("reminderID", r.ID.Hex()), zap.Error(err))
	}
	return nil
}

// inProject keeps the sessions that may hear about the task.
func (a *Activities) inProject(ctx context.Context, list []eventmodel.Session, t *taskmodel.Task) ([]eventmodel.Session, error) {
	routes, err := a.sessions.ListRoutes(ctx)
	if err != nil {
		return nil, fmt.Errorf("read project rules for reminder: %w", err)
	}
	var out []eventmodel.Session
	for i := range list {
		if eventmodel.MayHear(eventmodel.ProjectsOf(routes, &list[i]), &list[i], t.ID, t.ProjectID) {
			out = append(out, list[i])
		}
	}
	return out, nil
}

// finish records the outcome and, for a one-time reminder, switches it off.
func (a *Activities) finish(ctx context.Context, r *model.Reminder, at time.Time, status string) error {
	if err := a.record(ctx, r, at, status, false); err != nil {
		return err
	}
	if r.IsOneTime() {
		if err := a.reminders.Disable(ctx, r.ID); err != nil {
			return fmt.Errorf("disable one-time reminder: %w", err)
		}
	}
	a.announce(ctx, r)
	return nil
}

// sessionText is what the session reads: where the message comes from, then
// the text, cut so the whole stays within the direct-message limit.
func sessionText(t *taskmodel.Task, message string) string {
	head := fmt.Sprintf("Scheduled by iamhero for %s %s:\n", t.Key, t.Title)
	room := agentmsg.MaxDirectText - utf8.RuneCountInString(head)
	if room < 1 {
		head, room = fmt.Sprintf("Scheduled by iamhero for %s:\n", t.Key), agentmsg.MaxDirectText-40
	}
	if utf8.RuneCountInString(message) > room {
		message = string([]rune(message)[:room-1]) + "…"
	}
	return head + message
}

// shortID is the first 8 characters of a session id, as the Sessions page
// shows it.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
