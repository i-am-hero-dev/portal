package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A person stopped a session, but its keeper did not answer, so the agent may
// still run. The stop is written down next to the keeper. From then on the
// runner tries to end the agent, also after a restart and after the hub closed
// the run, and then removes what the run had.

const stoppedByOwner = "Stopped by owner"

// stoppedSession is what the stop needs later: the hub's end of the run can
// take the saved session away.
type stoppedSession struct {
	Session string `json:"session"`
	Epoch   int64  `json:"epoch"`
	Docker  bool   `json:"docker,omitempty"`
}

func stoppedPath(data, run string) string {
	return filepath.Join(keeperBase(data, run), "stopped.json")
}

// stopLater writes the stop down and goes on trying.
func (p *keeperPool) stopLater(f *followed) error {
	row, err := p.record(f.id)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(stoppedSession{Session: f.id, Epoch: f.epoch, Docker: row.Spec.Options["backend"] == SandboxDocker})
	if err != nil {
		return fmt.Errorf("encode the stop: %w", err)
	}
	path := stoppedPath(p.data, f.run)
	if err = os.WriteFile(path+".tmp", raw, 0o600); err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		return fmt.Errorf("save the stop: %w", err)
	}
	p.endStopped(f.run, p.stopAgainEvery())
	return nil
}

// endAllStopped goes on with the stops of earlier runner processes.
func (p *keeperPool) endAllStopped() {
	if p == nil || p.host == nil {
		return
	}
	paths, err := filepath.Glob(stoppedPath(p.data, "*"))
	if err != nil {
		p.log.Warn("find stopped sessions", zap.Error(err))
	}
	for _, path := range paths {
		if run := filepath.Base(filepath.Dir(path)); runIDRe.MatchString(run) {
			p.endStopped(run, 0)
		}
	}
}

// endStopped tries until the agent is gone and its files are removed, or the
// runner stops. It takes no slot and does not keep the machine awake.
func (p *keeperPool) endStopped(run string, wait time.Duration) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			sleepCtx(p.ctx, wait)
			wait = p.stopAgainEvery()
			if p.ctx.Err() != nil {
				return
			}
			raw, err := os.ReadFile(stoppedPath(p.data, run))
			if errors.Is(err, os.ErrNotExist) {
				return // cleaned
			}
			if _, taken := p.busy.LoadOrStore(run, true); taken {
				wait = p.pollEvery() // it is still followed or finished: not for long
				continue
			}
			var s stoppedSession
			if err == nil {
				err = json.Unmarshal(raw, &s)
			}
			if err == nil {
				err = p.finishStopped(proto.WithLeaseEpoch(p.ctx, s.Epoch), run, &s)
			}
			p.busy.Delete(run)
			if err != nil && p.ctx.Err() == nil {
				p.log.Warn("end a stopped session", zap.String("run", run), zap.Error(err))
			}
		}
	}()
}

func (p *keeperPool) finishStopped(ctx context.Context, run string, s *stoppedSession) error {
	// Before the hub is asked: every question counts there as a sign of life of
	// the run, which has to end also when the agent does not.
	var err error
	if !p.keepersGone(ctx, run) {
		err = p.endAgent(ctx, run, s.Session, s.Docker)
	} else if s.Docker { // its box can outlive the keeper
		err = transport.Engine{}.RemoveKeptSandbox(ctx, s.Session)
	}
	if err != nil {
		return err
	}
	beat, cancel := context.WithTimeout(ctx, 5*time.Second)
	reply, err := p.hub.Readopt(beat, run, s.Epoch)
	cancel()
	if runEnded(err) || err == nil && !model.IsLive(reply.State) {
		if copies := p.copies(run); len(copies) > 0 {
			return p.keepCopies(ctx, run, s.Session, copies)
		}
		err = p.keepConversation(run, s.Session, filepath.Join(p.data, "runs", run))
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errNoConversation) {
			p.log.Warn("keep the conversation of a stopped session", zap.String("run", run), zap.Error(err))
		}
		return p.cleanup(run, s.Session)
	}
	if err != nil {
		return err
	}
	// Said again: the agent does not run any more.
	code := -1
	if err = p.reportExit(ctx, run, &proto.Report{SessionID: s.Session, ExitCode: &code, Error: stoppedByOwner}); err != nil {
		return err
	}
	return p.cleanAndReport(ctx, run, s.Session, false)
}
