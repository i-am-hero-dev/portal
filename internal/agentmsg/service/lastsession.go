package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// toLastSession is the fallback of TaskChanged for a task nobody holds: after
// report_progress and release_task the claim is gone, yet the owner's next
// comment on the task in review should still reach the session that did the
// work. The message is a direct message to that session, so it travels the
// same queue and channel as one typed on the sessions page.
//
// It queues nothing when:
//   - the change was not made by the owner (a user actor); a returned
//     question is the exception, the triage never answers itself. The actor of an
//     MCP call is "<token>#<X-Iamhero-Session header>", and that header is
//     not guaranteed to equal the Claude Code session id the hooks report,
//     so the session's own changes cannot be told apart exactly. Skipping
//     every agent and system change is the safe side: the session never
//     gets its own comment echoed back.
//   - no session worked on the task, or its channel is not live: a message
//     nobody polls for would only sit in the queue, and the comment stays
//     on the task as before.
//   - in a shared tenant, only other members' sessions worked on it.
func (s *Service) toLastSession(ctx context.Context, t *taskmodel.Task, c task.Change, now time.Time) {
	if s.cfg.Intervals == nil || s.cfg.Sessions == nil {
		return
	}
	tenantID := tenant.Get(ctx)
	who := actor.FromContext(ctx, tenantID)
	if who.Type != actor.TypeUser && c.Kind != task.ChangeReturned {
		return
	}
	text := sessionLine(t.Key, c, byName(who))
	if text == "" {
		return
	}
	ivs, err := s.ownIntervals(ctx, t.ID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("agent message: task sessions", zap.String("task", t.Key), zap.Error(err))
		return
	}
	last := lastInterval(ivs)
	if last == nil {
		return
	}
	s.directTo(ctx, t, last.SessionID, clip(text, textLimit(c.Kind)), byName(who), now)
}

// personal reports whether the request's tenant is the person's own.
func personal(ctx context.Context) bool {
	tid := tenant.Get(ctx)
	return actor.OwnerOr(ctx, tid) == tid
}

// ownIntervals returns the task's intervals; in a shared tenant only those of
// the person's own sessions, so one's older session is still found after
// another member's worked on the task.
func (s *Service) ownIntervals(ctx context.Context, taskID bson.ObjectID) ([]eventmodel.Interval, error) {
	ivs, err := s.cfg.Intervals.IntervalsForTask(ctx, taskID)
	if err != nil || len(ivs) == 0 || personal(ctx) {
		return ivs, err
	}
	ids := make([]string, 0, len(ivs))
	for i := range ivs {
		ids = append(ids, ivs[i].SessionID)
	}
	mine, err := s.leaseSessions(ctx, ids)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for i := range mine {
		own[mine[i].SessionID] = true
	}
	return slices.DeleteFunc(ivs, func(iv eventmodel.Interval) bool { return !own[iv.SessionID] }), nil
}

// directTo queues a direct message for a session if it has a live channel,
// and reports whether it did. A missing or channel-less session is not an
// error: the caller falls back to another target or stays silent.
func (s *Service) directTo(ctx context.Context, t *taskmodel.Task, sessionID, text, by string, now time.Time) bool {
	return s.directAs(ctx, t, bson.NewObjectID(), sessionID, text, by, now)
}

// directAs is directTo with the id of the message: the same one sent again is not queued twice.
func (s *Service) directAs(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, sessionID, text, by string, now time.Time) bool {
	sess, err := s.cfg.Sessions.FindSession(ctx, sessionID)
	if err != nil {
		if !errors.Is(err, agentevent.ErrSessionNotFound) {
			logctx.L(ctx, s.cfg.Logger).Warn("agent message: session", zap.String("task", t.Key), zap.Error(err))
		}
		return false
	}
	if !sess.HasLiveChannel(now) {
		return false
	}
	m := &agentmsg.Message{
		ID: id, TenantID: tenant.Get(ctx), SessionID: sessionID,
		// No TaskID: a message with one would also be pending for the next
		// claim holder of the task (Pending matches by task) and arrive twice.
		// The task key is in the text.
		Kind: agentmsg.KindDirect, Text: text, By: by,
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
	}
	if err := s.cfg.Storage.Insert(ctx, m); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("queue session message", zap.String("task", t.Key), zap.Error(err))
		return false
	}
	return true
}

// sessionLine is the text a session reads for a change; "" for changes that
// are not worth a message (no-op status, release).
func sessionLine(key string, c task.Change, by string) string {
	switch c.Kind {
	case task.ChangeComment:
		return key + " comment by " + by + ": " + c.Text
	case task.ChangeAnswer, task.ChangeReturned:
		return c.Text // already "<KEY> <Qn> answered: …" lines
	case task.ChangeAttachment:
		return key + " attachment by " + by + ": " + c.Text
	case task.ChangeLink:
		return key + " link by " + by + ": " + c.Text
	case task.ChangeStatus:
		if c.From == c.To {
			return ""
		}
		return key + " moved " + c.From + " → " + c.To + " (by " + by + ")"
	}
	return ""
}

// lastInterval picks the interval of the session that worked on the task
// most recently: an open one (still bound) wins, then the latest end. Nil
// for no intervals.
func lastInterval(ivs []eventmodel.Interval) *eventmodel.Interval {
	var best *eventmodel.Interval
	for i := range ivs {
		if best == nil || newerInterval(&ivs[i], best) {
			best = &ivs[i]
		}
	}
	return best
}

func newerInterval(a, b *eventmodel.Interval) bool {
	switch {
	case a.To == nil && b.To == nil:
		return a.From.After(b.From)
	case a.To == nil:
		return true
	case b.To == nil:
		return false
	}
	return a.To.After(*b.To)
}
