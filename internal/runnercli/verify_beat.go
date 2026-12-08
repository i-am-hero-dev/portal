package runnercli

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// errRunStopped: the owner stopped the run, or the hub ended it, while
// verify was running.
var errRunStopped = errors.New("the run was stopped during verify")

// beatDuring runs fn while heartbeating "running" to the hub, as watch does
// for the agent: verify takes minutes, and without beats the hub would end
// the run as silent (HERO-285 review). A Stop or an ended run cancels fn.
func (a *autoRun) beatDuring(ctx context.Context, fn func(context.Context) (VerifyResult, error)) (VerifyResult, error) {
	vctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stopped atomic.Bool
	every := a.l.Beat
	if every <= 0 {
		every = 30 * time.Second
	}
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-vctx.Done():
				return
			case <-tick.C:
			}
			rep, err := a.report(model.RunRunning, nil)
			switch {
			case errors.Is(err, ErrRunGone):
				a.log.Info("the hub ended the run during verify")
			case err != nil:
				a.log.Warn("heartbeat during verify", zap.Error(err))
				continue
			case rep.Cancel:
				a.log.Info("the owner stopped the run during verify")
			default:
				continue
			}
			stopped.Store(true)
			cancel()
			return
		}
	}()
	res, err := fn(vctx)
	if stopped.Load() {
		return res, errRunStopped
	}
	return res, err
}
