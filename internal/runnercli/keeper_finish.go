package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// How long the end of a session is tried again. Docker now and then does not
// answer in time, and a session that nobody ends keeps its task and its place.
// The removal waits less: it holds a lock that other sessions need.
const (
	stopAgentFor = 10 * time.Minute
	removeFor    = time.Minute
)

// again repeats do with growing pauses until it works, the time is over or ctx
// ends. It returns the last error.
func (p *keeperPool) again(ctx context.Context, run string, limit time.Duration, do func() error) error {
	until, wait := utc.Now().Add(limit), time.Second
	for {
		err := do()
		if err == nil || ctx.Err() != nil || utc.Now().Add(wait).After(until) {
			return err
		}
		p.log.Warn("the end of a session failed, trying again", zap.String("run", run), zap.Duration("in", wait), zap.Error(err))
		sleepCtx(ctx, wait)
		wait = min(2*wait, 30*time.Second)
	}
}

// removeRest removes what a failed Remove left. The host has forgotten the
// session by then, also when its box is still there.
func (p *keeperPool) removeRest(run, id string, docker bool) error {
	ctx := context.WithoutCancel(p.ctx) // as Remove: a runner that stops ends it too
	if err := p.agentGone(ctx, run); err != nil {
		return err
	}
	if docker {
		call, end := context.WithTimeout(ctx, 30*time.Second)
		defer end()
		if err := (transport.Engine{}).RemoveKeptSandbox(call, id); err != nil {
			return err
		}
	}
	return p.forget(id)
}

// An incomplete journal cannot be acknowledged or retried past the hole.
// Reconfirm ownership before stopping a process that might have moved.
func (p *keeperPool) abortStream(ctx context.Context, s agent.Session, run, id string, cause error) error {
	epoch, ok := proto.LeaseEpoch(ctx)
	if !ok {
		return errors.Join(cause, ErrStaleEpoch)
	}
	var grant *proto.ReportReply
	err := outlastLimit(ctx, func() (e error) {
		beat, end := context.WithTimeout(ctx, 5*time.Second)
		defer end()
		grant, e = p.hub.Readopt(beat, run, epoch)
		return e
	})
	if err != nil || grant.State != model.RunRunning {
		return errors.Join(cause, err, ErrRunGone)
	}
	stop, release := context.WithTimeout(ctx, 10*time.Second)
	stopErr := s.Stop(stop)
	release()
	code := -1
	err = p.reportExit(ctx, run, &proto.Report{SessionID: id, ExitCode: &code, Error: trimReason(cause.Error())})
	if err != nil {
		return errors.Join(cause, stopErr, err)
	}
	return errors.Join(cause, stopErr, p.cleanAndReport(ctx, run, id, false))
}

// reportExit tells the hub that the session ended. Nothing is cleaned up
// before the hub confirms it, so a lost answer is asked for again.
func (p *keeperPool) reportExit(ctx context.Context, run string, rep *proto.Report) error {
	rep.State, rep.KeeperSession = model.RunExited, true
	return retryDelivery(ctx, func() error {
		_, err := p.hub.Report(ctx, run, rep)
		return err
	})
}

// cleanAndReport removes what the session had. A folder in the report tells
// the hub that the owner can continue the conversation there. finished: the
// session ended well, so the commits in its copy of a repo are delivered.
func (p *keeperPool) cleanAndReport(ctx context.Context, run, id string, finished bool) error {
	kept, err := p.endSessionFolder(ctx, run, id, finished)
	if errors.Is(err, errNotKept) {
		p.log.Warn("session cannot be taken over", zap.String("run", run), zap.Error(err))
	} else if err != nil {
		return fmt.Errorf("cleanup session: %w", err)
	}
	return p.reportCleaned(ctx, run, id, kept)
}

// reportCleaned has 15 s also when the runner stops, but waits out a rate limit only
// while the session is ours.
func (p *keeperPool) reportCleaned(ctx context.Context, run, id, kept string) error {
	t := tries{first: time.Second}
	return outlastLimit(ctx, func() error {
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return t.run(end, func() error {
			_, err := p.hub.Report(end, run, &proto.Report{State: model.RunCleaned, SessionID: id, Folder: kept})
			return err
		})
	})
}
