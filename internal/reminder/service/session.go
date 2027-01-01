package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// SessionLookup finds a session of the caller's tenant. It is the agent
// event storage: a session of another tenant is reported as not found.
type SessionLookup interface {
	FindSession(ctx context.Context, sessionID string) (*eventmodel.Session, error)
	// ListRoutes returns the rules that say which project a session works in.
	ListRoutes(ctx context.Context) ([]eventmodel.Route, error)
}

// WithSessions turns on the "session" channel. Without it a session
// reminder is refused (ErrSessionsOff) instead of being stored and never sent.
func (s *Service) WithSessions(l SessionLookup) *Service {
	s.sessions = l
	return s
}

// ChangeNotifier tells open task pages that something on a task changed
// (the live hub). Fire-and-forget; nil = no push.
type ChangeNotifier interface {
	TaskPanel(tenantID, taskID, panel string)
}

// WithNotifier makes the scheduled-messages card of open pages refresh when
// a message is scheduled or cancelled from elsewhere (MCP, another tab).
func (s *Service) WithNotifier(n ChangeNotifier) *Service {
	s.notifier = n
	return s
}

func (s *Service) notify(r *model.Reminder) {
	if s.notifier != nil && r.Channel == model.ChannelSession {
		s.notifier.TaskPanel(r.TenantID, r.TaskID.Hex(), "reminders")
	}
}

// createSession stores a scheduled message to a Claude Code session. The
// target is chosen when the reminder is created (the session must exist in
// this tenant), but only its selector is kept: the session that receives the
// text is looked up again at fire time, because the session id can change.
func (s *Service) createSession(ctx context.Context, t *taskmodel.Task, in *reminder.CreateInput) (*model.Reminder, error) {
	if s.sessions == nil {
		return nil, reminder.ErrSessionsOff
	}
	text := strings.TrimSpace(in.Message)
	if text == "" || utf8.RuneCountInString(text) > agentmsg.MaxDirectText {
		return nil, reminder.ErrSessionText
	}
	cron := strings.Join(strings.Fields(in.Cron), " ")
	// Exactly one of cron and at: a one-time message is the default, cron
	// stays available for a repeating one.
	if (cron == "") == (in.At == nil) {
		return nil, reminder.ErrSessionWhen
	}
	r := &model.Reminder{
		TenantID: tenant.MustGet(ctx), TaskID: t.ID, Channel: model.ChannelSession,
		OwnerID: actor.OwnerOr(ctx, tenant.MustGet(ctx)),
		Message: text, Enabled: true, ProjectOnly: in.ProjectOnly, CreatedAt: utc.Now(),
	}
	switch {
	case in.At != nil:
		at := in.At.UTC()
		if !at.After(utc.Now()) {
			return nil, reminder.ErrAtNotFuture
		}
		r.At = &at
	case len(strings.Fields(cron)) != 5:
		return nil, reminder.ErrInvalidCron
	default:
		r.Cron = cron
	}
	sess, err := s.sessions.FindSession(ctx, strings.TrimSpace(in.SessionID))
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, reminder.ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find session for reminder: %w", err)
	}
	if in.ProjectOnly {
		routes, rerr := s.sessions.ListRoutes(ctx)
		if rerr != nil {
			return nil, fmt.Errorf("read project rules for reminder: %w", rerr)
		}
		if !eventmodel.MayHear(eventmodel.ProjectsOf(routes, sess), sess, t.ID, t.ProjectID) {
			return nil, reminder.ErrSessionProject
		}
	}
	r.SessionID, r.SessionName, r.Cwd, r.Machine = sess.SessionID, sess.DisplayName(), sess.Cwd, sess.Machine
	if in.StartIfNone {
		if err := allowStart(ctx, t, r); err != nil {
			return nil, err
		}
	}
	if err := s.storage.Create(ctx, r); err != nil {
		return nil, err
	}
	if err := s.scheduler.Upsert(ctx, r); err != nil {
		if delErr := s.storage.Delete(ctx, r.ID); delErr != nil {
			logctx.L(ctx, s.log).Error("rollback session reminder after schedule failure", zap.Error(delErr))
		}
		return nil, err
	}
	s.notify(r)
	logctx.L(ctx, s.log).Info("session message scheduled", zap.String("task", t.Key), zap.String("session", r.SessionID), zap.Bool("oneTime", r.IsOneTime()))
	return r, nil
}
