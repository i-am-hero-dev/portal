package runnercli

import (
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"
)

// nextStep is the next group of events, or that the poll is due. A due poll and a waiting
// group take turns: select picks at random, and either could starve the other.
func nextStep(ctx context.Context, poll <-chan time.Time, groups <-chan []agent.Event, polled bool) ([]agent.Event, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if polled {
		select {
		case batch, ok := <-groups:
			if !ok {
				return nil, false, errStreamClosed
			}
			return batch, false, nil
		default:
		}
	}
	select {
	case <-poll:
		return nil, true, nil
	default:
	}
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case <-poll:
		return nil, true, nil
	case batch, ok := <-groups:
		if !ok {
			return nil, false, errStreamClosed
		}
		return batch, false, nil
	}
}

// maintain is what a follower does at each poll. finished: it has ended the session, with
// this exit code and reason.
func (p *keeperPool) maintain(ctx context.Context, f *followed, relay *approvalRelay, ended bool,
	code int, reason string) (finished bool, _ int, _ string, err error) {
	s := f.session()
	p.syncLimit(ctx, f)
	if f.limit != nil && f.limit.Over && !ended {
		return true, code, "usage limit: " + f.limit.Said, p.endSession(ctx, s, f.run, f.id)
	}
	if _, isCodex := s.(*hostedCodex); !isCodex {
		var e error
		if err = p.serving(ctx, f, relay, func(ctx context.Context) { e = p.nextCommand(ctx, f) }); err != nil {
			return false, code, reason, err
		}
		if errors.Is(e, errGoalTurnLost) || errors.Is(e, errFinished) { // the work itself had finished
			return true, 0, "", p.endSession(ctx, s, f.run, f.id)
		} else if e != nil {
			p.log.Warn("dispatch command", zap.Error(e))
		}
	}
	return false, code, reason, relay.sync(ctx, p, s, f.run, f.id, f.epoch)
}

// serving makes a call while the loop goes on with the approvals: an answer must reach the
// agent also while the call is slow. Only this goroutine has the relay.
func (p *keeperPool) serving(ctx context.Context, f *followed, relay *approvalRelay, call func(context.Context)) error {
	s, run, id, epoch := f.session(), f.run, f.id, f.epoch
	calling, cancel := context.WithCancel(ctx)
	defer cancel()
	// A ticker of its own: the tick of the loop stays pending, so commands and a limit that is
	// over get their turn between sends that each take longer than a poll.
	poll := time.NewTicker(p.pollEvery())
	defer poll.Stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call(calling)
	}()
	for {
		select {
		case <-done:
			return nil
		case <-poll.C:
			if err := relay.sync(ctx, p, s, run, id, epoch); err != nil {
				cancel()
				<-done
				return err
			}
		}
	}
}
