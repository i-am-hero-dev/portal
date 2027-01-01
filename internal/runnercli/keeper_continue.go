package runnercli

import (
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/claude/client"

	"iamhero.dev/pkg/utc"
)

// lockTaken: the session's lock was not free, so nothing was started or sent.
// It may be taken for a moment by this very process: the host closed just now
// had it, and a program that is being started keeps a copy of every open file
// until it runs. A retry therefore waits for it. The library returns either
// error.
func lockTaken(err error) bool {
	return errors.Is(err, agent.ErrHeld) || errors.Is(err, client.ErrHeldElsewhere)
}

// heldFor is how long a retry waits for the lock once more to start the agent.
// The host was opened with the lock free (see reopen), so this is a short wait;
// each try may leave one more note about the recovery in the session.
const heldFor = time.Second

// continueOnceFree is continueAgent, tried again while the lock is taken.
func (p *keeperPool) continueOnceFree(ctx context.Context, f *followed, first string) (sent bool, err error) {
	for end := utc.Now().Add(heldFor); ; {
		sent, err = p.continueAgent(ctx, f, first)
		if !lockTaken(err) || utc.Now().After(end) || ctx.Err() != nil {
			return sent, err
		}
		sleepCtx(ctx, 100*time.Millisecond)
	}
}

// continueAgent reports whether a message was sent. An error means none was.
func (p *keeperPool) continueAgent(ctx context.Context, f *followed, first string) (sent bool, err error) {
	h := p.hostOf(f.run)
	if err = h.Retry(ctx, f.id); err == nil {
		return hasEvent(f, f.held, agent.EventRecovered), nil
	}
	switch state(h, f.id) {
	case agent.StateIntervention, agent.StateFailed:
		return false, err
	case agent.StateLive, agent.StateBusy:
		return false, nil // the library found its agent again by itself
	}
	if hasEvent(f, f.next-1, agent.EventTurnEnd) {
		return false, nil // it had finished; the follower closes the session
	}
	// The agent died before it confirmed its first message, so the library
	// knows of no turn to continue. The task may never have reached it.
	text := keeperRecoveryMessage(agent.Recovery{})
	if first != "" {
		text += "\n\nThe task was: " + first
	}
	if err = h.Send(ctx, f.id, text); err != nil {
		if st := state(h, f.id); st == agent.StateLive || st == agent.StateBusy {
			return true, nil
		}
		return false, err
	}
	return true, nil
}
