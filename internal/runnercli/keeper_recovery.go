package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"go.uber.org/zap"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

var errKeeperBlocked = errors.New("keeper lost while waiting for approval")

func lostKeeperReason(relay *approvalRelay) error {
	if len(relay.sources) > 0 {
		return errors.Join(errKeeperLost, errKeeperBlocked)
	}
	return errKeeperLost
}

// errHoldEnded: a person stopped the held session and it is cleaned up.
var errHoldEnded = errors.New("held session stopped")

var errKeeperLost = errors.New("keeper stopped during a turn")

// The registry retains tool input locally. Never copy it into a report or push.
func keeperRecoveryMessage(r agent.Recovery) string {
	return agent.RecoveryMessage(r) + " Treat the interrupted call as unconfirmed. Check the working tree, git history, task and external receipts before repeating any side effect."
}

func (c *Client) keeperIssue(ctx context.Context, data, run, id, issue string) error {
	return c.keeperIssueAfter(ctx, data, run, id, issue, time.Second)
}

func (c *Client) keeperIssueAfter(ctx context.Context, data, run, id, issue string, first time.Duration) error {
	epoch, ok := proto.LeaseEpoch(ctx)
	if !ok || epoch <= 0 {
		return ErrStaleEpoch
	}
	t := &tries{first: first}
	return outlastLimit(ctx, func() error { return c.tellLoss(ctx, data, run, id, issue, t) })
}

// lossReport is one loss with its number. One loss is one report, however often it is
// sent: a person may have retried the session after a try whose answer was lost.
type lossReport struct {
	c    *Client
	run  string
	loss *numberedReport
	send func(context.Context) error
	t    *tries
	// close gives the turn of the run back.
	close func()
}

// tellLoss returns a rate limit, so that the heartbeat gets the turn during the wait.
func (c *Client) tellLoss(ctx context.Context, data, run, id, issue string, t *tries) error {
	l, err := c.newLoss(ctx, data, run, id, issue, t)
	if err != nil {
		return err
	}
	defer l.close()
	return l.waitOut(ctx, l.try(ctx))
}

func (c *Client) newLoss(ctx context.Context, data, run, id, issue string, t *tries) (*lossReport, error) {
	loss, done, err := c.numberReport(ctx, run, &proto.Report{State: model.RunPreparing, KeeperSession: true, SessionID: id, KeeperIssue: issue})
	if err != nil {
		return nil, err
	}
	send := func(ctx context.Context) error {
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		reply, err := loss.send(call, c.numbered.Load)
		if err != nil {
			return err
		}
		if issue == model.KeeperMissing || issue == model.KeeperFailed || issue == model.CodexLost {
			if reply.State != model.RunFailed {
				return errors.New("hub did not confirm terminal keeper failure")
			}
			reg, openErr := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
			if openErr != nil {
				return openErr
			}
			return reg.Delete(id)
		}
		if reply.Cancel {
			return ErrRunGone
		}
		return nil
	}
	return &lossReport{c: c, run: run, loss: loss, send: send, t: t, close: func() { c.reports.keep(run, false); done() }}, nil
}

func (l *lossReport) try(ctx context.Context) error {
	return l.t.run(ctx, func() error { return l.send(ctx) })
}

// waitOut waits in place for a loss that may be applied: only it keeps its number through a
// refusal, and no heartbeat with a number may overtake it. Another refusal is returned.
func (l *lossReport) waitOut(ctx context.Context, err error) error {
	var waited time.Duration
	for {
		wait, limited := rateLimited(err)
		if !limited || !l.loss.unsure {
			return err
		}
		l.c.reports.keep(l.run, true)
		if !waitRefused(ctx, &waited, wait) {
			return errors.Join(err, ctx.Err())
		}
		err = l.try(ctx)
	}
}

// Only after Readopt. In particular never recreate a missing workspace by
// constructing a transport or opening a session in its place.
func (c *Client) checkRecoveryFolder(ctx context.Context, log *zap.Logger, data, run, id, work string) error {
	info, err := os.Lstat(work)
	if err == nil && filepath.IsAbs(work) && info.IsDir() {
		return nil
	}
	return errors.Join(errors.New("keeper workspace unavailable"), c.tellLost(ctx, log, data, run, id, model.KeeperMissing, lostBeat, nil))
}

// hold keeps the grant alive without sending anything until a person retries
// the session (nil) or stops it (errHoldEnded). A cancelled grant ends the
// hold; shutdown leaves both the registry and worktree in place.
func (p *keeperPool) hold(ctx context.Context, f *followed, issue string, stop <-chan struct{}) error {
	recovery := untilStop(ctx, stop) // a Stop ends each wait for a refusal
	if err := p.hub.keeperIssueAfter(recovery, p.data, f.run, f.id, issue, p.waits(f.run).retry); err != nil {
		if halted(recovery) {
			return p.endHeld(ctx, f)
		}
		// A session that is to stop is not shown as lost any more.
		beat, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if reply, e := p.hub.Readopt(beat, f.run, f.epoch); e == nil && reply.Cancel && model.IsLive(reply.State) {
			return p.endHeld(ctx, f)
		}
		return err
	}
	p.log.Info("hosted session awaits Retry", zap.String("run", f.run), zap.String("issue", issue))
	ticks := p.waits(f.run).retryTick
	if ticks == nil {
		poll := time.NewTicker(p.pollEvery())
		defer poll.Stop()
		ticks = poll.C
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stop:
			return p.endHeld(ctx, f)
		case <-ticks:
			again, err := p.takeRetry(recovery, f)
			if again {
				return nil
			}
			if err != nil {
				// Even without a host, keep listening for Retry and Stop.
				// The heartbeat ends the hold if the lease is gone.
				p.log.Debug("look for a retry", zap.String("run", f.run), zap.Error(err))
			}
		}
	}
}

// endHeld ends a held session that a person stopped.
func (p *keeperPool) endHeld(ctx context.Context, f *followed) error {
	unsent, cancel := context.WithTimeout(ctx, 15*time.Second) // the end of the session matters more
	defer cancel()
	if err := p.sendUnsent(unsent, f); err != nil {
		p.log.Warn("events of a stopped session stay local", zap.String("run", f.run), zap.Error(err))
	}
	code, reason := -1, stoppedByOwner
	alive := p.endUnreached(ctx, f)
	if alive != nil {
		if err := p.stopLater(f); err != nil {
			p.log.Warn("the agent of a stopped session is not ended later", zap.String("run", f.run), zap.Error(err))
		}
		reason += ". Its agent does not answer and may still run: end it on that computer"
	}
	if err := p.reportExit(ctx, f.run, &proto.Report{SessionID: f.id, ExitCode: &code, Error: reason}); err != nil {
		return err
	}
	if alive != nil { // its folder and conversation are still in use
		return alive
	}
	if err := p.cleanAndReport(ctx, f.run, f.id, false); err != nil {
		return err
	}
	return errHoldEnded
}

// deliverAndHold delivers a session and holds it whenever its agent is lost.
func (p *keeperPool) deliverAndHold(ctx context.Context, f *followed, issue string, stopHold <-chan struct{}) error {
	if err := p.waitsAlready(f); err != nil {
		return err
	}
	_, codexSession := f.session().(*hostedCodex)
	if f.restarted && issue == "" && !codexSession {
		// If the last runner stopped between its retry and the confirmation,
		// the hub still shows the session as lost and refuses its approvals.
		if err := p.nextCommand(ctx, f); err != nil {
			p.log.Warn("reconcile commands", zap.String("run", f.run), zap.Error(err))
		}
	}
	for {
		var err error
		if issue == "" {
			err = p.deliver(ctx, f)
		}
		if errors.Is(err, errKeeperLost) {
			issue = model.KeeperLost
			if errors.Is(err, errKeeperBlocked) {
				issue = model.KeeperBlocked
			}
		}
		if issue == "" || ctx.Err() != nil {
			return err
		}
		// Fence outstanding writes before waiting for owner recovery.
		if !codexSession {
			p.sealCommands(ctx, f.run, f.id)
		}
		p.stopAsking(f.slot) // it takes no message until a person retries
		if err = p.hold(ctx, f, issue, stopHold); err != nil {
			if errors.Is(err, errHoldEnded) {
				return nil
			}
			return err
		}
		issue = ""
	}
}
