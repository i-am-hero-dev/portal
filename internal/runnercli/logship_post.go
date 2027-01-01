package runnercli

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Start ships in the background until stop is called; stop sends what is
// left (also after ctx ended: the last lines of a stopped run are the
// interesting ones) and waits for it.
func (s *LogShipper) Start(ctx context.Context) (stop func()) {
	every := s.Every
	if every == 0 {
		every = shipEvery
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				// stop ends the wait for a rate limit, not a request on its way. A run that
				// ended leaves what is pending to the last flush.
				if ctx.Err() == nil {
					_ = s.flush(untilStop(ctx, quit), false) //nolint:errcheck // what was refused is kept
				}
			case <-quit:
				fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second) // the run's end waits, without beats
				defer cancel()
				// The hub did not take a refused chunk: it is sent again, within the same time.
				if err := outlastLimit(fctx, func() error { return s.flush(fctx, true) }); err != nil {
					s.Log.Debug("send the last of the run log", zap.Error(err))
				}
				return
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(quit) }); <-done }
}

// keepSnapshot leaves a snapshot that was not sent for the next flush.
func (s *LogShipper) keepSnapshot(dirty bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapDirty = s.snapDirty || dirty
}

// post sends one chunk; false means stop (the hub ended the run). An error means that the
// hub did not take it: a rate limit, or a wait for one that was ended.
func (s *LogShipper) post(ctx context.Context, text string, replace bool) (bool, error) {
	err := s.Send.SendLog(ctx, s.RunID, text, replace)
	switch {
	case err == nil:
	case errors.Is(err, errNotSent): // it waits for the next flush
		return true, err
	case runEnded(err):
		s.mu.Lock()
		s.gone = true
		s.mu.Unlock()
		return false, nil
	default:
		if _, limited := rateLimited(err); limited {
			return true, err
		}
		// Dropped, not retried: a retry could repeat lines. Debug only: a hub
		// that is briefly away is not news, the run itself reports it.
		s.Log.Debug("send run log", zap.Error(err))
	}
	return true, nil
}
