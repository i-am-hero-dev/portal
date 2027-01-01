package service

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mcptool"
)

// trackInterval keeps the (session, task, from, to) intervals in step with the binding. sess is
// the session before the event. It never fails the event, which is stored: a missed interval costs
// the transcript split until the next event repairs it.
func (s *Service) trackInterval(ctx context.Context, sess *model.Session, h *model.Hook, upd *model.SessionUpdate, now time.Time) {
	var err error
	switch {
	case releases(h):
		err = s.released(ctx, sess, h, now)
	case s.cfg.Intervals == nil:
	case upd.Unbind:
		err = s.cfg.Intervals.CloseIntervals(ctx, h.SessionID, now)
	case upd.Bind != nil:
		err = s.claimed(ctx, h.SessionID, *upd.Bind, now)
	default:
		err = s.keepOpen(ctx, sess, h.SessionID, now)
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("track session interval", zap.String("session", h.SessionID), zap.Error(err))
	}
}

func releases(h *model.Hook) bool {
	return h.HookEvent == model.HookPostToolUse && mcptool.IsIamhero(h.ToolName, model.ShortReleaseTask) && !h.ToolFailed
}

// endsBinding reports whether h releases the task that the session was bound to.
// An old plugin does not name the task.
func endsBinding(sess *model.Session, h *model.Hook) bool {
	return releases(h) && sess.Bound() && (h.TaskKey == "" || h.TaskKey == sess.TaskKey)
}

// released handles a release that the hook tells of.
func (s *Service) released(ctx context.Context, sess *model.Session, h *model.Hook, now time.Time) error {
	if endsBinding(sess, h) {
		return s.endTask(ctx, sess, h.SessionID, *bindingOf(sess), now)
	}
	if h.TaskKey == "" {
		return nil
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, h.TaskKey)
	var known *errx.Error
	if errors.As(err, &known) && known.Kind() == errx.KindNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	return s.endTask(ctx, sess, h.SessionID, model.Binding{TaskID: t.ID, TaskKey: t.Key}, now)
}

// claimed opens the interval of a claim. A release that was handled while this
// event was on its way found nothing to end, so the claim is looked at again.
func (s *Service) claimed(ctx context.Context, sessionID string, b model.Binding, now time.Time) error {
	if err := s.cfg.Intervals.BindInterval(ctx, sessionID, b, now); err != nil {
		return err
	}
	if gone, err := s.letGo(ctx, b.TaskID); err != nil || !gone {
		return err
	}
	return s.endTask(ctx, nil, sessionID, b, now)
}

// keepOpen repairs what a failed read or write left: an open interval whose claim
// is gone ends, and a binding without one gets it. The event may have read the
// binding before a release, so the task has to be held.
func (s *Service) keepOpen(ctx context.Context, sess *model.Session, sessionID string, now time.Time) error {
	ivs, err := s.intervalsOf(ctx, sessionID)
	if err != nil {
		return err
	}
	cur := newestOpen(ivs)
	if cur != nil {
		gone, err := s.letGo(ctx, cur.TaskID)
		if err != nil {
			return err
		}
		if gone {
			return s.endTask(ctx, nil, sessionID, *cur.Binding(), now)
		}
	}
	if !sess.Bound() {
		return nil
	}
	if openOn(ivs, *sess.TaskID) != nil || cur != nil && !model.NewerClaim(sess.BindID, cur.BindID) {
		return nil
	}
	if s.cfg.Claims != nil {
		held, err := s.heldBy(ctx, sess, sess.SessionID, ivs, *sess.TaskID, now)
		if err != nil || held[*sess.TaskID] == nil {
			return err
		}
	}
	next := bindingOf(sess)
	if sess.BindID != nil {
		next.ID = *sess.BindID
	}
	from := now
	if cur != nil {
		from = model.StartAfter(now)
	}
	for i := range ivs { // no answer of the task before is taken from it
		if to := ivs[i].To; to != nil && model.StartAfter(*to).After(from) {
			from = model.StartAfter(*to)
		}
	}
	return s.cfg.Intervals.SwitchInterval(ctx, sess.SessionID, &model.IntervalSwitch{End: cur, At: now, Next: next, From: from})
}
