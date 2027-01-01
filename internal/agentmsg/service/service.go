// Package service implements the agent inbox: it turns task changes into
// messages for the claim holder and hands them to delivery channels.
package service

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ task.Watcher = (*Service)(nil)

// Config holds the dependencies of Service.
type Config struct {
	Storage agentmsg.Storage
	Tasks   agentmsg.TaskReader
	Logger  *zap.Logger
	// Sessions checks the target of a direct message; nil disables
	// SendToSession (the hub sets it, unit tests of task messages need not).
	Sessions agentmsg.SessionFinder
	// Intervals finds the session that last worked on a task; nil disables
	// the fallback delivery to that session (needs Sessions too).
	Intervals agentmsg.TaskIntervals
	// Assignments is told which messages a session has seen; nil: no task waits for that.
	Assignments agentmsg.Assignments
	// Clock is the time source; nil means utc.Now.
	Clock func() time.Time
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	switch {
	case c.Storage == nil:
		return errors.New("agentmsg: storage is required")
	case c.Tasks == nil:
		return errors.New("agentmsg: task reader is required")
	case c.Logger == nil:
		return errors.New("agentmsg: logger is required")
	}
	return nil
}

// Service is the agent inbox.
type Service struct {
	cfg Config
	now func() time.Time
}

// New validates cfg and creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	now := cfg.Clock
	if now == nil {
		now = utc.Now
	}
	return &Service{cfg: cfg, now: now}, nil
}

// TaskChanged queues a message for the agent holding the task; with no
// active claim it falls back to the session that last worked on the task
// (toLastSession). Nothing is queued when the holder made the change itself (the agent does not need its own comment back). Errors are
// logged: a failed message must never fail the comment or status change.
func (s *Service) TaskChanged(ctx context.Context, c task.Change) {
	t, err := s.cfg.Tasks.FindByID(ctx, c.TaskID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Debug("agent message: task not readable", zap.String("task", c.TaskID.Hex()), zap.Error(err))
		return
	}
	now := s.now()
	if c.Kind == task.ChangeAnswer || c.Kind == task.ChangeReturned {
		s.routeAnswer(ctx, t, c, now)
		return
	}
	holder := c.Holder
	if holder == nil {
		holder = t.Claim
	}
	if holder == nil || (c.Kind != task.ChangeRelease && !holder.ActiveAt(now)) {
		// Nobody holds the task: the last session that worked on it may
		// still be listening on its channel.
		s.toLastSession(ctx, t, c, now)
		return
	}
	s.toHolder(ctx, t, c, holder, now)
}

// toHolder queues a task message: whichever session holds the task reads it.
func (s *Service) toHolder(ctx context.Context, t *taskmodel.Task, c task.Change, holder *taskmodel.Claim, now time.Time) {
	who := actor.FromContext(ctx, tenant.Get(ctx))
	if actor.MayHold(who.ID, holder.ActorID) {
		return
	}
	kind, text := classify(c)
	if kind == "" {
		return
	}
	m := &agentmsg.Message{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), TaskID: t.ID, TaskKey: t.Key,
		Kind: kind, Text: clip(text, textLimit(c.Kind)), By: byName(who),
		HolderActorID: holder.ActorID, HolderName: holder.HolderName(),
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
	}
	if err := s.cfg.Storage.Insert(ctx, m); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("queue agent message", zap.String("task", t.Key), zap.Error(err))
	}
}

// classify maps a change to a message kind. Leaving in_progress for
// anything but review/done (back to todo, blocked, cancelled) or losing the
// claim means "stop": the owner wants the agent to halt.
func classify(c task.Change) (kind, text string) {
	switch c.Kind {
	case task.ChangeComment:
		return agentmsg.KindComment, c.Text
	case task.ChangeAnswer, task.ChangeReturned:
		return agentmsg.KindComment, c.Text
	case task.ChangeAttachment:
		return agentmsg.KindAttachment, c.Text
	case task.ChangeLink:
		return agentmsg.KindLink, c.Text
	case task.ChangeRelease:
		return agentmsg.KindPause, "your claim was released"
	case task.ChangeStatus:
		if c.From == c.To {
			return "", ""
		}
		text = c.From + " → " + c.To
		if c.From == taskmodel.StatusInProgress && c.To != taskmodel.StatusReview && c.To != taskmodel.StatusDone {
			return agentmsg.KindPause, "moved " + text
		}
		return agentmsg.KindStatus, text
	}
	return "", ""
}

func byName(a actor.Actor) string {
	if a.Type == actor.TypeUser || a.Name == "" {
		return "the owner"
	}
	return a.Name
}

// clip cuts s to n runes, marking the cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
