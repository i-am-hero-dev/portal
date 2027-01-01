package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"
	"iamhero.dev/internal/runner/proto"
)

type commandHost interface {
	SendCommand(context.Context, string, agent.Command) (agent.Outcome, error)
	InterruptCommand(context.Context, string, string, ...string) (agent.Outcome, error)
	CommandOutcome(context.Context, string, string) (agent.Outcome, error)
	SetGoal(context.Context, string, agent.Goal) error
}

func (p *keeperPool) commandExchange(ctx context.Context, run, id string, q *proto.CommandRequest) (proto.CommandReply, error) {
	q.Session = id
	var reply proto.CommandReply
	err := p.hub.post(ctx, fmt.Sprintf(proto.PathSessionCommandsFmt, run), q, &reply)
	return reply, err
}

func (p *keeperPool) dispatchCommand(ctx context.Context, run, id string) error {
	_, err := p.processCommand(ctx, run, id, proto.CommandNext)
	return err
}

// processCommand handles one command and returns it, nil when there was none.
func (p *keeperPool) processCommand(ctx context.Context, run, id, op string) (*proto.SessionCommand, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	q := &proto.CommandRequest{Op: op}
	if op == proto.CommandNext {
		q.Goal = p.goalVersion(run, id)
	}
	reply, err := p.commandExchange(ctx, run, id, q)
	if err != nil || reply.Command == nil {
		return nil, err
	}
	if reply.Command.Kind == proto.CommandRetry {
		return reply.Command, p.settleRetry(ctx, run, id, reply, op == proto.CommandPeek)
	}
	if reply.Command.Kind == proto.CommandFinish {
		return reply.Command, errFinished
	}
	return reply.Command, handleCommand(ctx, p.hostOf(run), id, reply, func(q *proto.CommandRequest) error {
		_, e := p.commandExchange(ctx, run, id, q)
		return e
	})
}

// confirmCommands reconciles the last echoes at the end of a turn: a person may
// have sent several messages. One that stays as it was has no news.
func (p *keeperPool) confirmCommands(ctx context.Context, run, id string) error {
	last := ""
	for {
		c, err := p.processCommand(ctx, run, id, proto.CommandPeek)
		if errors.Is(err, errGoalTurnLost) || errors.Is(err, errFinished) {
			return nil // the close settles it as uncertain
		}
		if err != nil {
			return err
		}
		if c == nil || c.ID == last {
			return nil
		}
		last = c.ID
	}
}

// finishCommands seals the session after its turn. more: it goes on for one
// turn instead, because its goal changed; allowed says whether it may.
func (p *keeperPool) finishCommands(ctx context.Context, run, id string, allowed bool) (more bool, err error) {
	if err = p.confirmCommands(ctx, run, id); err != nil {
		return false, err
	}
	q := &proto.CommandRequest{Op: proto.CommandClose}
	if allowed {
		q.Goal = p.goalVersion(run, id)
	}
	reply, err := p.commandExchange(ctx, run, id, q)
	if err != nil || !reply.Grant || reply.Command == nil {
		return false, err
	}
	if p.startGoalTurn(ctx, p.hostOf(run), run, id, reply) {
		return true, nil
	}
	_, err = p.commandExchange(ctx, run, id, &proto.CommandRequest{Op: proto.CommandClose})
	return false, err
}

// settleTurn is finishCommands for a session that may have been stopped: the
// hub takes no commands for it any more, and its agent must end all the same.
func (p *keeperPool) settleTurn(ctx context.Context, run, id string, allowed bool) (more bool, err error) {
	more, err = p.finishCommands(ctx, run, id, allowed)
	if err != nil && !runEnded(err) && p.stopAsked(ctx, run) {
		return false, nil
	}
	return more, err
}

// stopAsked asks the hub whether the session was told to stop.
func (p *keeperPool) stopAsked(ctx context.Context, run string) bool {
	epoch, _ := proto.LeaseEpoch(ctx)
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reply, err := p.hub.Readopt(call, run, epoch)
	return err == nil && reply.Cancel
}

func handleCommand(ctx context.Context, h commandHost, id string, r proto.CommandReply, post func(*proto.CommandRequest) error) error {
	c := r.Command
	if c.Kind == proto.CommandGoal {
		return handleGoal(ctx, h, id, c, post)
	}
	if c.Kind == proto.CommandGoalTurn && !r.Grant && c.State == proto.CommandSending {
		if has, err := hasCommand(ctx, h, id, c); err != nil {
			return err
		} else if !has {
			return errGoalTurnLost
		}
	}
	var out agent.Outcome
	var err error
	switch {
	case !r.Grant:
		out, err = h.CommandOutcome(ctx, id, c.ID)
	case c.Kind == proto.CommandInterrupt:
		out, err = h.InterruptCommand(ctx, id, c.ID, c.Keeper)
	default:
		out, err = h.SendCommand(ctx, id, agent.Command{ID: c.ID, Keeper: c.Keeper, Text: c.Text})
	}
	if err != nil && !errors.Is(err, agent.ErrKeeperChanged) && out.State != agent.FailedCommand && (r.Grant || out.State != agent.Uncertain) {
		// A transient transport failure is not evidence of non-delivery.
		return err
	}
	receipt := func(state string) error {
		return post(&proto.CommandRequest{Op: proto.CommandReceipt, ID: c.ID, Keeper: c.Keeper, State: state})
	}
	if out.Keeper != c.Keeper || errors.Is(err, agent.ErrKeeperChanged) {
		return receipt(proto.CommandUncertain)
	}
	switch out.State {
	case agent.PendingCommand:
		return nil
	case agent.FailedCommand:
		return receipt(proto.CommandFailed)
	case agent.Delivered, agent.Accepted:
		if c.State == proto.CommandSending {
			if err = receipt(proto.CommandDelivered); err != nil {
				return err
			}
		}
		if out.State == agent.Accepted || c.Kind == proto.CommandInterrupt {
			return receipt(proto.CommandExecuted)
		}
		return nil
	default:
		return receipt(proto.CommandUncertain)
	}
}

// firstCommand opens the command list of a new session, however long the hub refuses
// that while the run lives, and then sends what waits there.
func (p *keeperPool) firstCommand(ctx context.Context, r *proto.Run, id, keeper string) error {
	err := outlastLimit(ctx, func() error {
		_, e := p.commandExchange(tryFor(ctx, startFor), r.ID, id, &proto.CommandRequest{Op: proto.CommandOpen, Keeper: keeper, Rules: r.Rules != ""})
		return e
	})
	if err != nil {
		return fmt.Errorf("persist first command: %w", err)
	}
	// Once granted, a lost response is reconciled by the follower.
	if err = p.dispatchCommand(ctx, r.ID, id); err != nil {
		p.log.Warn("reconcile first command", zap.Error(err))
	}
	return nil
}
