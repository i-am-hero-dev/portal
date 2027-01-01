package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// startFor is how long one step of a hosted session's start may take.
const startFor = 60 * time.Second

// errStoppedEarly: the hub ended the run before its agent worked.
var errStoppedEarly = errors.New("stopped before its agent started")

// errNotAttached: the agent process did not get ready for its first message.
var errNotAttached = errors.New("attach keeper")

// errNotRolledBack: what a failed start left could not be removed, so its agent
// may still be there.
var errNotRolledBack = errors.New("rollback hosted startup")

func (l *Loop) launchHosted(ctx context.Context, r *proto.Run) {
	ctx = proto.WithLeaseEpoch(ctx, r.LeaseEpoch)
	err := l.launchTwice(ctx, r, l.createHosted)
	if err == nil {
		return
	}
	l.Log.Warn("start hosted session", zap.String("run", r.ID), zap.Error(err))
	gone := !errors.Is(err, errNotRolledBack)
	if r.Pipeline != model.CodexPipeline {
		if live, _ := inspectKeeper(l.Cfg.DataDir, r.ID); live { //nolint:errcheck // an unreadable keeper counts as live
			gone = false
		} else {
			report := l.hostedReport(ctx, r.ID)
			stop := l.beating(func() { // it can take minutes, also after a stop
				if _, e := report(model.RunPreparing, nil); e != nil {
					l.Log.Warn("heartbeat during teardown", zap.Error(e))
				}
			})
			dropKit(l.Cfg.DataDir, r.ID, l.Log)
			stop()
		}
		l.workspace().endCopies(ctx, r.ID, l.Log)
	}
	if ctx.Err() != nil || runEnded(err) {
		return
	}
	l.reportNotStarted(ctx, r.ID, err.Error(), gone)
}

// reportNotStarted ends a run whose agent never worked. An exited run is still
// live for the hub and keeps its place, so the run is reported cleaned as well,
// unless an agent may still be there (gone is false).
func (l *Loop) reportNotStarted(ctx context.Context, run, why string, gone bool) {
	code := -1
	reports := []*proto.Report{{State: model.RunExited, ExitCode: &code, Error: trimReason(why)}}
	if gone {
		reports = append(reports, &proto.Report{State: model.RunCleaned})
	}
	for _, rep := range reports {
		err := retryDelivery(ctx, func() error {
			_, e := l.Hub.Report(ctx, run, rep)
			return e
		})
		if err != nil {
			l.Log.Warn("report a run that did not start", zap.String("run", run), zap.String("state", rep.State), zap.Error(err))
			return
		}
	}
}

func (l *Loop) createHosted(ctx context.Context, r *proto.Run) error {
	if r.Pipeline == model.CodexPipeline {
		return l.createCodex(ctx, r)
	}
	if err := l.hostedReady(r); err != nil {
		return err
	}
	return l.startClaude(ctx, r, func() (host.Spec, client.SessionConfig, error) {
		work, err := l.hostedFolder(ctx, r)
		if err != nil {
			return host.Spec{}, client.SessionConfig{}, notFilled(err)
		}
		spec, cfg, err := l.firstConfig(ctx, r, work)
		return spec, cfg, notFilled(err)
	})
}

// startClaude prepares a session and starts its agent.
func (l *Loop) startClaude(ctx context.Context, r *proto.Run, prepare func() (host.Spec, client.SessionConfig, error)) error {
	return l.startTwice(ctx, r, func() error {
		spec, cfg, err := prepare()
		if err != nil {
			return err
		}
		if err = l.startPrepared(ctx, r, &spec, &cfg); err != nil {
			l.dropBox(ctx, r.ID, spec.ID)
		}
		return err
	})
}

// startTwice starts an agent once more that did not get ready in time, as on a machine
// under heavy load or one that just woke. It was given no message yet, so nothing is
// done twice. The second try is a new session: the library cannot start a session
// again whose first start failed. The review of a commit has launchTwice instead.
func (l *Loop) startTwice(ctx context.Context, r *proto.Run, start func() error) error {
	for again := false; ; again = true {
		err := start()
		if err == nil || again || r.ReviewCommit != "" || ctx.Err() != nil || !errors.Is(err, errNotAttached) || errors.Is(err, errNotRolledBack) || errors.Is(err, errStoppedEarly) {
			return err
		}
		l.Log.Warn("the agent did not start, one more try", zap.String("run", r.ID), zap.Error(err))
	}
}

// startPrepared starts the session with a heartbeat: two tries can take longer
// than the hub waits for one, and a Stop has to end them.
func (l *Loop) startPrepared(ctx context.Context, r *proto.Run, spec *host.Spec, cfg *client.SessionConfig) error {
	start, stop := l.beatStart(ctx, r.ID)
	err := l.keepers.startSession(start, r, spec, cfg)
	stop()
	if err != nil && start.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("%w: %w", errStoppedEarly, err)
	}
	return err
}

// beatStart heartbeats a hosted start. Its context ends with the lease, so a refusal is
// waited out for as long as that lasts.
func (l *Loop) beatStart(ctx context.Context, run string) (context.Context, func()) {
	report, last := l.hostedReport(ctx, run), utc.Now()
	start, stop := l.beatPreparing(ctx, func(state string, exit *int) (*proto.ReportReply, error) {
		reply, err := report(state, exit)
		if err == nil {
			last = utc.Now()
		} else if utc.Now().Sub(last) >= leaseSilence {
			err = errors.Join(err, ErrStaleEpoch)
		}
		return reply, err
	}, l.Log)
	return beaten(start), stop
}
