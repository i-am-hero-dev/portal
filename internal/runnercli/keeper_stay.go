package runnercli

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/proto"
)

// A session that stays (proto.Run.Stay) does not end after its turn: the runner
// tells the hub that the turn is over and waits for the next message.

// errFinished: the hub has no more messages for a session that stays.
var errFinished = errors.New("the session is not needed any more")

// runSlot is what a session takes on this machine while its agent works: one of
// the sessions that may run at once, and a machine that does not sleep. One that
// waits for its next message takes neither.
type runSlot struct {
	p *keeperPool
	// codex: a Codex session may take a kept place. Set once, at the start.
	codex   bool
	mu      sync.Mutex
	release func() // nil = it takes nothing
	lent    bool   // the machine stays awake, and another session may have the place
}

func (p *keeperPool) newSlot(s agent.Session) *runSlot {
	_, codex := s.(*hostedCodex)
	return &runSlot{p: p, codex: codex}
}

// lend gives the place away for a wait that must not end with the machine asleep.
func (l *runSlot) lend() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.release != nil && !l.lent {
		l.p.count(l.codex, -1)
		l.lent = true
	}
}

func (l *runSlot) take() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.release == nil {
		l.p.count(l.codex, 1)
		l.release = l.p.stayAwake()
	} else if l.lent {
		l.p.count(l.codex, 1)
		l.lent = false
	}
}

// tryTake is take for a session that has a message but did not begin its turn: it
// gets a place only when one is free.
func (l *runSlot) tryTake() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.release == nil {
		if !l.p.claim(l) {
			return false
		}
		l.release = l.p.stayAwake()
	} else if l.lent {
		if !l.p.claim(l) {
			return false
		}
		l.lent = false
	}
	return true
}

func (l *runSlot) leave() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.p.stopAsking(l)
	if l.release != nil {
		l.release()
		if !l.lent {
			l.p.count(l.codex, -1)
		}
		l.release, l.lent = nil, false
	}
}

// maxTellFull is how often the hub hears that a message found no place.
const maxTellFull = time.Minute

// nextCommand hands the agent its next message. One that waits gives its place
// back when there is none, and needs one before it gets any that starts a turn.
func (p *keeperPool) nextCommand(ctx context.Context, f *followed) error {
	if !f.waits {
		return p.dispatchCommand(ctx, f.run, f.id)
	}
	c, err := p.pendingCommand(ctx, f, false)
	switch {
	case err != nil:
		return err
	case c == nil:
		f.slot.leave()
		return nil
	case c.State == proto.CommandDelivered:
		// Only its receipt is missing. Next would also hand over a message that
		// was queued just now, for which there may be no place.
		_, err = p.processCommand(ctx, f.run, f.id, proto.CommandPeek)
		return err
	case c.State == proto.CommandSending, // sent before a restart, and nothing passes it
		c.Kind == proto.CommandFinish, c.Kind == proto.CommandRetry, f.slot.tryTake():
		return p.dispatchCommand(ctx, f.run, f.id)
	case time.Since(f.fullAt) < maxTellFull:
		return nil
	}
	if _, err = p.pendingCommand(ctx, f, true); err == nil {
		f.fullAt = time.Now()
	}
	return err
}

func (p *keeperPool) pendingCommand(ctx context.Context, f *followed, full bool) (*proto.SessionCommand, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reply, err := p.commandExchange(ctx, f.run, f.id, &proto.CommandRequest{Op: proto.CommandPending, Full: full})
	return reply.Command, err
}

// waitsAlready is for a session that an earlier runner process started: one whose
// last turn is over needs a place for the next, like any that waits.
func (p *keeperPool) waitsAlready(f *followed) error {
	if !f.restarted || !f.stay {
		return nil
	}
	turn, err := p.readTurn(f.run)
	if err == nil && turn.Seq > 0 {
		f.waits = true
		f.slot.leave()
	}
	return err
}
