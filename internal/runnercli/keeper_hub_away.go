package runnercli

import (
	"cmp"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// hubAwayError: the hub neither confirmed nor refused the lease of a run whose
// session was being opened.
type hubAwayError struct {
	run string
	err error
}

func (e *hubAwayError) Error() string { return e.err.Error() }
func (e *hubAwayError) Unwrap() error { return e.err }

// leaseError marks an error that another try may not have.
func leaseError(run string, err error) error {
	if runEnded(err) || errors.Is(err, ErrRevoked) || errors.Is(err, ErrPairingGone) {
		return err
	}
	return &hubAwayError{run: run, err: err}
}

// awayRuns are the runs that h could not open because the hub was away, with
// the reason of each.
func awayRuns(h *host.Host) map[string]error {
	out := map[string]error{}
	for _, e := range h.LoadErrors() {
		if away := (*hubAwayError)(nil); errors.As(e, &away) {
			out[away.run] = away.err
		}
	}
	return out
}

func (p *keeperPool) hubAwayRuns(shared *host.Host) map[string]error {
	if p == nil {
		return nil
	}
	out := awayRuns(shared)
	p.own.Range(func(_, h any) bool { maps.Copy(out, awayRuns(h.(*host.Host))); return true })
	return out
}

// openLater opens a session once the hub answers again. Its agent works on
// meanwhile, and the hub waits for the runner for a while before it gives the
// session up. So the tries go on until the hub says yes or no. The session
// keeps its slot and its folder all that time. adopt goes on with the answer
// and reports whether the session is followed now.
func (p *keeperPool) openLater(run string, codex bool, reason error, runtime KeeperRuntime, adopt func() bool) {
	p.wg.Add(1)
	p.count(codex, 1)
	p.busy.Store(run, true)
	release := sync.OnceFunc(p.stayAwake())
	log := p.log.With(zap.String("run", run))
	log.Warn("the hub did not confirm the session's lease: trying again", zap.Error(reason))
	go func() {
		defer p.wg.Done()
		defer p.count(codex, -1)
		defer release()
		// The hub has given the session up by then; it only cannot say so.
		defer time.AfterFunc(cmp.Or(p.giveUp, model.ReadoptionTimeout), release).Stop()
		for {
			sleepCtx(p.ctx, p.pollEvery())
			if p.ctx.Err() != nil {
				break
			}
			if err := p.closeOwn(p.ctx, run); err != nil { // of the try before
				log.Warn("close session host", zap.Error(err))
			}
			h, err := p.openOwn(p.ctx, run, runtime)
			if err != nil {
				log.Warn("open the session", zap.Error(err))
				continue
			}
			if len(awayRuns(h)) > 0 {
				continue
			}
			log.Info("the hub answers about the session again")
			if adopt() {
				return // the follower holds the folder from here
			}
			break
		}
		p.busy.Delete(run)
	}()
}
