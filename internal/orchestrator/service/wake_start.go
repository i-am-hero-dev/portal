package service

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// startWoken starts the run, if there is a machine to take it. A run that waits
// for one fails after some minutes, and nobody would be told of the events.
func (s *Service) startWoken(ctx context.Context, set *model.Settings, w *wakeUp, through time.Time) error {
	if err := s.cfg.Own.Ready(actor.WithOwner(ctx, set.OwnerID), set.ProjectID); err != nil {
		return err
	}
	text, log := w.say()
	run, err := s.startThrough(ctx, set.ProjectID, text, w.mail, log, through)
	if err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator woken", zap.String("project_id", set.ProjectID.Hex()), zap.String("run", run.RunID.Hex()),
		zap.Int("events", len(w.events)), zap.String("step", string(w.step)))
	return s.keepWhy(ctx, set, "")
}

// say is the text of the first message and the log of the run. The text comes first: what it
// had no room for is no reason in the log.
func (w *wakeUp) say() (string, *model.Log) {
	text, told := w.text()
	log := model.NewLog(w.reasons())
	log.FreeSessions, log.Told = w.free, told
	return text, log
}

// notStarted keeps the reason of a refusal for the owner. The events stay for
// the next look; any other failure is for the caller to try again.
func (s *Service) notStarted(ctx context.Context, set *model.Settings, err error, again time.Time) (Next, error) {
	var refused *errx.Error
	switch {
	case !errors.As(err, &refused) || refused.Kind() == errx.KindInternal:
		return Next{}, err
	case errors.Is(err, orchestrator.ErrOff), errors.Is(err, orchestrator.ErrPaused):
		return Next{Over: true}, nil
	case errors.Is(err, orchestrator.ErrLimit):
		return Next{At: s.now().Add(noticeRetry)}, nil // that look waits for the next day, once the owner is told
	case errors.Is(err, orchestrator.ErrRunning): // another start won: its turn is open
		return Next{At: earlier(again, s.now().Add(turnLook))}, nil
	case errors.Is(err, errOwnerChanged):
		return Next{At: s.now().Add(settle)}, nil // the next look reads for the new owner
	}
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator not started", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
	return Next{At: again}, s.keepWhy(ctx, set, refused.Error())
}

func (s *Service) keepWhy(ctx context.Context, set *model.Settings, why string) error {
	if set.NotStarted == why {
		return nil
	}
	if err := s.cfg.Store.SetNotStarted(ctx, set.ProjectID, why); err != nil {
		return err
	}
	s.changed(ctx, set.ProjectID)
	return nil
}
