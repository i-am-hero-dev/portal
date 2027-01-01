package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// launchTimeout ends a retry that hangs. The recipes' hooks have time limits of
// their own, for each repo.
const launchTimeout = time.Hour

// takeRetry looks for a retry a person asked for and carries it out. true: the
// session runs again. Only the grant permits it: a retry whose grant got lost
// is reported as uncertain, never repeated.
func (p *keeperPool) takeRetry(ctx context.Context, f *followed) (bool, error) {
	call, cancel := context.WithTimeout(ctx, 15*time.Second)
	reply, err := p.commandExchange(call, f.run, f.id, &proto.CommandRequest{Op: proto.CommandNext})
	cancel()
	if err != nil || reply.Command == nil || reply.Command.Kind != proto.CommandRetry {
		return false, err
	}
	c := reply.Command
	state := proto.CommandUncertain
	if reply.Grant {
		if err = p.retry(ctx, f, c); err == nil {
			return true, nil
		}
		p.log.Warn("retry hosted session", zap.String("run", f.run), zap.Error(err))
		state = proto.CommandFailed
	}
	if e := retryDelivery(ctx, func() error { return p.receipt(ctx, f, c, state) }); e != nil {
		p.log.Warn("report retry", zap.String("run", f.run), zap.Error(e))
	}
	return false, nil
}

func (p *keeperPool) receipt(ctx context.Context, f *followed, c *proto.SessionCommand, state string) error {
	_, err := p.commandExchange(ctx, f.run, f.id, &proto.CommandRequest{Op: proto.CommandReceipt, ID: c.ID, Keeper: c.Keeper, State: state})
	return err
}

// retry reopens the session with new credentials and lets the library continue
// it: an agent that still runs is only released, otherwise a new one starts in
// the same conversation and gets one self-check message. An error means that
// nothing was sent and the session is still held.
func (p *keeperPool) retry(ctx context.Context, f *followed, c *proto.SessionCommand) error {
	ctx, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	if p.launch == nil {
		return errors.New("this runner cannot start sessions")
	}
	var r *proto.Run
	err := outlastLimit(ctx, func() (e error) {
		r, e = p.hub.relaunch(ctx, f.run)
		return e
	})
	if err != nil {
		return fmt.Errorf("get new credentials: %w", err)
	}
	row, err := p.record(f.id)
	if err != nil {
		return err
	}
	cfg, err := p.launch(ctx, r, f.id, row.Spec.WorkDir)
	if err != nil {
		return fmt.Errorf("prepare the session: %w", err)
	}
	// A review that waited reads the task as the hub has it now.
	if err = freshReviewFile(row.Spec.WorkDir, r); err != nil {
		return err
	}
	if err = p.markSecrets(r); err != nil {
		return err
	}
	s, err := p.reopen(ctx, f, &cfg)
	stopping := s != nil && f.replace(s)
	if err != nil {
		return err
	}
	if stopping {
		return errors.New("the session is stopping")
	}
	if g := r.Goal; g != nil {
		// The new agent starts with the newest goal, not with the one it lost.
		if err = setGoal(ctx, p.hostOf(f.run), f.id, g); err != nil {
			return fmt.Errorf("set the goal: %w", err)
		}
	}
	f.held = s.Log().Last()
	sent, err := p.continueOnceFree(ctx, f, firstMessage(r))
	if err != nil {
		return fmt.Errorf("start the agent: %w", err)
	}
	f.answerLoss()
	// From here the agent may have the message: whatever fails now, the
	// session is followed again and its events tell what happened.
	if f.isStopping() { // asked for while the agent was starting
		if e := s.Stop(ctx); e != nil {
			p.log.Warn("stop retried session", zap.String("run", f.run), zap.Error(e))
		}
	}
	return p.resumed(ctx, f, c, sent)
}

func firstMessage(r *proto.Run) string {
	if r.Start != nil && r.Start.Prompt != "" {
		return r.Start.Prompt
	}
	return r.Title
}

// reopen replaces the session's host by one that can start an agent. With an
// error it still returns the session if a host has it: the session stays held
// there, and the owner can press Retry again. No new agent starts before the hub
// has every event of the old host, so the page has no hole there.
func (p *keeperPool) reopen(ctx context.Context, f *followed, cfg *client.SessionConfig) (agent.Session, error) {
	if err := p.sendUnsent(ctx, f); err != nil { // of the retry before
		return nil, err
	}
	// A previous retry may have closed the host and failed to open its
	// replacement. Its final events were drained above. Only an existing
	// host has a log to flush and a cursor to commit.
	var unsentErr error
	if _, ok := p.own.Load(f.run); ok {
		pub, err := p.publisher(f) // before the close: it belongs to the old host
		if err != nil {
			return nil, err
		}
		f.unsent = &oldEvents{log: f.session().Log(), pub: pub}
		if err = p.sendUnsent(ctx, f); err != nil {
			return nil, err // the host is still there
		}
		f.unsent = &oldEvents{log: f.session().Log(), pub: pub}
		if err = p.closeOwn(ctx, f.run); err != nil {
			return nil, fmt.Errorf("close session host: %w", err)
		}
		// The library adds the note about a loss only after it saved the loss, so
		// one can come after the first send. The close waits for it, except when
		// only the connection to the agent was lost.
		unsentErr = p.sendUnsent(ctx, f)
		if f.unsent != nil {
			// The next host has its own cursor, which the old one must not write.
			pub.commit = func(context.Context, string, int64) error { return nil }
		}
	}
	row, err := p.record(f.id)
	if err != nil {
		return nil, err
	}
	var s agent.Session
	err = retryDeliveryAfter(ctx, p.waits(f.run).retry, func() error {
		s = nil
		e := p.closeOwn(ctx, f.run) // of the try before
		if e != nil {
			return e
		}
		h, e := p.openOwn(p.ctx, f.run, func(context.Context, string, string) (client.SessionConfig, error) { return *cfg, nil })
		if e != nil {
			return e
		}
		if s, e = h.Get(f.id); e != nil {
			s = nil
			return errors.Join(e, p.closeOwn(ctx, f.run))
		}
		// Opened without the lock, the host would tell of the old loss only
		// after the retry, as if the new agent were lost.
		if e = errors.Join(h.LoadErrors()...); lockTaken(e) {
			if p.onReopenLocked != nil {
				p.onReopenLocked()
			}
			return e
		}
		return nil
	})
	if s == nil {
		return nil, fmt.Errorf("reopen the session: %w", err)
	}
	f.next = max(row.NextSeq, 1)
	if err != nil {
		return s, fmt.Errorf("reopen the session: %w", err)
	}
	if attachIssue(s) != "" { // the old agent may still run behind its keeper
		return s, errors.New("reopen the session: its keeper does not answer")
	}
	return s, unsentErr
}

// resumed tells the hub that the session runs again. It must know before
// anything else is sent for the session, so this waits as long as the lease
// lasts.
func (p *keeperPool) resumed(ctx context.Context, f *followed, c *proto.SessionCommand, sent bool) error {
	keeper := keeperID(f.session())
	if keeper == "" {
		keeper = c.Keeper // the turn had ended: no agent was started
	}
	c.Keeper = keeper
	for {
		err := retryDeliveryAfter(ctx, p.waits(f.run).retry, func() error { return p.resume(ctx, f.run, f.id, c.ID, keeper) })
		if err == nil {
			break
		}
		if runEnded(err) || ctx.Err() != nil || halted(ctx) {
			p.log.Warn("confirm retry", zap.String("run", f.run), zap.Error(err))
			return nil //nolint:nilerr // the agent runs; following it shows the outcome
		}
	}
	if sent {
		return nil // executed once the agent takes the message
	}
	if err := retryDelivery(ctx, func() error { return p.receipt(ctx, f, c, proto.CommandExecuted) }); err != nil {
		p.log.Warn("report retry", zap.String("run", f.run), zap.Error(err))
	}
	return nil
}

func (p *keeperPool) resume(ctx context.Context, run, id, command, keeper string) error {
	_, err := p.commandExchange(ctx, run, id, &proto.CommandRequest{Op: proto.CommandResume, ID: command, Keeper: keeper})
	return err
}

// settleRetry handles a retry seen while the session is followed. The agent is
// there, so nothing is sent; a runner that stopped right after its retry left
// the confirmation behind. proven: the agent has just shown a sign of life.
func (p *keeperPool) settleRetry(ctx context.Context, run, id string, r proto.CommandReply, proven bool) error {
	c := r.Command
	s, err := p.hostOf(run).Get(id)
	if err != nil {
		return err
	}
	if c.State == proto.CommandSending {
		if k := keeperID(s); k != "" {
			c.Keeper = k
		}
		if err = p.resume(ctx, run, id, c.ID, c.Keeper); err != nil {
			return err
		}
	}
	if !r.Grant && !proven {
		return nil
	}
	return p.receipt(ctx, &followed{run: run, id: id}, c, proto.CommandExecuted)
}
