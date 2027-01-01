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

// errGoalTurnLost: the runner stopped between the permission for one more turn
// and its message. The agent finished before that and waits for nothing.
var errGoalTurnLost = errors.New("the turn for the new goal was not started")

type goalSetter interface {
	SetGoal(context.Context, string, agent.Goal) error
}

// setGoal stores a version of the goal. The agent gets it with its next start
// or with the next message that begins a turn. A newer one stays.
func setGoal(ctx context.Context, h goalSetter, id string, g *proto.SessionGoal) error {
	err := h.SetGoal(ctx, id, agent.Goal{Version: g.Version, Text: g.Text})
	if errors.Is(err, agent.ErrStaleGoal) {
		return nil
	}
	return err
}

// goalVersion is the newest goal the session was given, 0 when it has none.
func (p *keeperPool) goalVersion(run, id string) int64 {
	s, err := p.hostOf(run).Get(id)
	if err != nil {
		return 0
	}
	g, ok := s.(agent.Goals)
	if !ok {
		return 0
	}
	return g.Goal().Desired.Version
}

func handleGoal(ctx context.Context, h goalSetter, id string, c *proto.SessionCommand, post func(*proto.CommandRequest) error) error {
	if c.Goal == nil {
		return errors.New("goal command without a goal")
	}
	state := proto.CommandExecuted
	if err := setGoal(ctx, h, id, c.Goal); errors.Is(err, agent.ErrUnsupported) || errors.Is(err, agent.ErrInvalidGoal) {
		state = proto.CommandFailed
	} else if err != nil {
		return err // the hub offers it again
	}
	return post(&proto.CommandRequest{Op: proto.CommandReceipt, Kind: proto.CommandGoal, ID: c.ID, Keeper: c.Keeper, State: state})
}

// startGoalTurn sends the message of a goal turn the hub just allowed. false:
// the agent does not have it and the session has to end.
func (p *keeperPool) startGoalTurn(lease context.Context, h commandHost, run, id string, r proto.CommandReply) bool {
	ctx, cancel := context.WithTimeout(lease, 15*time.Second)
	defer cancel()
	c := r.Command
	err := errors.New("goal turn without a goal")
	if c.Goal != nil {
		err = setGoal(ctx, h, id, c.Goal)
	}
	if err == nil {
		var granted bool
		granted, err = p.mayStartGoalTurn(lease, run, id, c)
		if err == nil && !granted {
			return false // a take-over or a stop came first
		}
	}
	ctx, cancel = context.WithTimeout(lease, 15*time.Second) // the hub may have taken its time
	defer cancel()
	if err == nil {
		err = handleCommand(ctx, h, id, r, func(q *proto.CommandRequest) error {
			_, e := p.commandExchange(ctx, run, id, q)
			return e
		})
	}
	if err != nil {
		p.log.Warn("start a turn for the new goal", zap.String("run", run), zap.Error(err))
	}
	has, lookupErr := hasCommand(ctx, h, id, c)
	if lookupErr != nil {
		return err == nil // nothing speaks against it
	}
	return has
}

// mayStartGoalTurn asks the hub for the start. A rate limit is no answer to that.
func (p *keeperPool) mayStartGoalTurn(lease context.Context, run, id string, c *proto.SessionCommand) (bool, error) {
	var start proto.CommandReply
	err := outlastLimit(lease, func() (e error) {
		ctx, cancel := context.WithTimeout(lease, 15*time.Second)
		defer cancel()
		start, e = p.commandExchange(ctx, run, id, &proto.CommandRequest{Op: proto.CommandStart, ID: c.ID, Keeper: c.Keeper, Goal: c.Goal.Version})
		return e
	})
	return start.Grant, err
}

// hasCommand reports whether the agent has this message or will get it.
func hasCommand(ctx context.Context, h commandHost, id string, c *proto.SessionCommand) (bool, error) {
	out, err := h.CommandOutcome(ctx, id, c.ID)
	if err != nil {
		return false, err
	}
	known := out.State == agent.PendingCommand || out.State == agent.Delivered || out.State == agent.Accepted
	return known && out.Keeper == c.Keeper, nil
}

// endSession seals and stops a session whose agent has nothing left to do.
func (p *keeperPool) endSession(ctx context.Context, s agent.Session, run, id string) error {
	err := retryDelivery(ctx, func() error {
		_, e := p.settleTurn(ctx, run, id, false)
		return e
	})
	if err != nil && !runEnded(err) {
		return err
	}
	return p.stopAgent(ctx, s, run)
}

// stopAgent stops the agent and removes its box. The runner's heartbeat goes on
// meanwhile.
func (p *keeperPool) stopAgent(ctx context.Context, s agent.Session, run string) error {
	return p.again(ctx, run, stopAgentFor, func() error {
		stop, end := context.WithTimeout(ctx, 15*time.Second)
		defer end()
		if err := s.Stop(stop); err != nil {
			return fmt.Errorf("stop agent: %w", err)
		}
		return nil
	})
}
