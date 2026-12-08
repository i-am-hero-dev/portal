package service

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
)

// trackInterval keeps the (session, task, from, to) intervals in step with
// the binding. Like claim renewal it never fails the event: the event is
// already stored, and a missed interval only costs the transcript split
// until the next event of the session repairs it.
//
// Rules: a claim (Bind) closes the intervals of other tasks and opens one;
// a release or SessionEnd (Unbind) closes them; any other event of a bound
// session makes sure an interval is open, which also repairs sessions that
// were bound before intervals existed.
func (s *Service) trackInterval(ctx context.Context, sessionID string, upd *model.SessionUpdate, linked *model.Binding, now time.Time) {
	if s.cfg.Intervals == nil {
		return
	}
	var err error
	switch {
	case upd.Unbind:
		err = s.cfg.Intervals.CloseIntervals(ctx, sessionID, now)
	case upd.Bind != nil:
		err = s.cfg.Intervals.BindInterval(ctx, sessionID, *upd.Bind, now)
	case linked != nil:
		err = s.cfg.Intervals.BindInterval(ctx, sessionID, *linked, now)
	}
	if err != nil {
		s.cfg.Logger.Warn("track session interval", zap.String("session", sessionID), zap.Error(err))
	}
}
