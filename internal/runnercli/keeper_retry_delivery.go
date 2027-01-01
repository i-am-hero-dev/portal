package runnercli

import (
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// retryDelivery sends up to four times, and waits out a rate limit besides.
func retryDelivery(ctx context.Context, send func() error) error {
	return retryDeliveryAfter(ctx, time.Second, send)
}

func retryDeliveryAfter(ctx context.Context, first time.Duration, send func() error) error {
	t := tries{first: first}
	return outlastLimit(ctx, func() error { return t.run(ctx, send) })
}

// outlastLimit sends again after each rate limit, when the hub said so, see waitRefused.
func outlastLimit(ctx context.Context, send func() error) error {
	var waited time.Duration
	for {
		err := send()
		wait, limited := rateLimited(err)
		if !limited || !waitRefused(ctx, &waited, wait) {
			if ctx.Err() != nil && limited {
				return ctx.Err()
			}
			return err
		}
	}
}

// tries counts the ordinary failures of one delivery, also over the refusals between them.
type tries struct {
	first time.Duration // the pause after the first failure, doubled after each
	made  int
}

// run leaves a rate limit to its caller.
func (t *tries) run(ctx context.Context, send func() error) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := send()
		if err == nil || runEnded(err) || errors.Is(err, ErrRevoked) || errors.Is(err, agent.ErrGap) {
			return err
		}
		if _, limited := rateLimited(err); limited {
			return err
		}
		if t.made++; t.made >= 4 {
			return err
		}
		sleepCtx(ctx, t.first<<(t.made-1))
	}
}

func (p *keeperPool) sealCommands(ctx context.Context, run, id string) {
	if _, e := p.commandExchange(ctx, run, id, &proto.CommandRequest{Op: proto.CommandClose}); e != nil && !runEnded(e) {
		p.log.Warn("seal commands", zap.Error(e))
	}
}
