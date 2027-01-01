package runnercli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// errNotEligible: another host of this process owns the record, or nobody may
// take it over.
var errNotEligible = errors.New("keeper not eligible for takeover")

// Every hosted Claude session has a host of its own over the shared registry.
// A session's configuration is fixed when its host opens it, and after a
// runner restart that configuration has no credentials. A retry therefore
// closes this one host and opens it again; the other sessions notice nothing.

// hostOf is the host that owns the run's session.
func (p *keeperPool) hostOf(run string) *host.Host {
	if h, ok := p.own.Load(run); ok {
		return h.(*host.Host)
	}
	return p.host
}

// openOwn opens the run's own host. The session is in it only if its record
// was there and could be taken over; the caller asks for it.
func (p *keeperPool) openOwn(ctx context.Context, run string, runtime KeeperRuntime) (*host.Host, error) {
	report := func(id string, e error) {
		p.log.Warn("keeper needs attention", zap.String("run", run), zap.String("session", id), zap.Error(e))
	}
	timeout := p.waits(run).attach
	h, err := p.hub.restoreKeeperHost(ctx, p.data, runtime, report, timeout, func(id string) bool { return id == run })
	if err != nil {
		return nil, fmt.Errorf("open session host: %w", err)
	}
	for _, e := range h.LoadErrors() {
		if !errors.Is(e, errNotEligible) && !errors.As(e, new(*hubAwayError)) { // see openLater
			report("", e)
		}
	}
	p.own.Store(run, h)
	return h, nil
}

// openEach opens the hosts of these runs side by side, so that several keepers
// that do not answer hold up the start no longer than one.
func (p *keeperPool) openEach(ctx context.Context, runs []string, runtime KeeperRuntime) {
	var wg sync.WaitGroup
	for _, run := range runs {
		wg.Go(func() {
			if _, err := p.openOwn(ctx, run, runtime); err != nil {
				p.log.Warn("keeper needs attention", zap.String("run", run), zap.Error(err))
			}
		})
	}
	wg.Wait()
}

// closeOwn stops the host and leaves its agent running, as a restart does.
func (p *keeperPool) closeOwn(ctx context.Context, run string) error {
	h, ok := p.own.LoadAndDelete(run)
	if !ok {
		return nil
	}
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return h.(*host.Host).Shutdown(end)
}

func (p *keeperPool) closeAllOwn(ctx context.Context) {
	var wg sync.WaitGroup
	p.own.Range(func(run, _ any) bool {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := p.closeOwn(ctx, run.(string)); err != nil {
				p.log.Warn("close session host", zap.String("run", run.(string)), zap.Error(err))
			}
		}()
		return true
	})
	wg.Wait()
}

// followed is one hosted session while this runner follows it.
type followed struct {
	run, id string
	epoch   int64
	// next is the first event the hub has not confirmed.
	next int64
	// held is the last event a retry answers (see answerLoss): a loss reported up to it is
	// the one the retry answers.
	held int64
	// unsent has the events of the host before a retry that the hub did not take.
	unsent *oldEvents
	// restarted: an earlier runner process started this session.
	restarted bool
	// review: a hosted review, which holds a restart while it is followed.
	review bool
	// farUntil is the unix time of the usage limit it waits for, 0 = none.
	farUntil atomic.Int64
	// stay: the session goes on after its turn, see keeper_stay.go.
	stay bool
	// waits: its last turn is over and the hub knows it. Only deliver uses it.
	waits bool
	// fullAt is when the hub was last told that a message found no place.
	fullAt time.Time
	slot   *runSlot
	// receipts are those of kept messages, by event number: their kept text is masked.
	receipts map[int64]string
	// limit: the login of the session is, or was, at its usage limit. Only the
	// loop that delivers the events uses it.
	limit *hostedLimit

	mu       sync.Mutex
	s        agent.Session
	stopping bool
}

func (f *followed) session() agent.Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s
}

// replace puts the reopened session in place. It reports whether a stop was
// asked for meanwhile, which then has to reach the new session too.
func (f *followed) replace(s agent.Session) (stopping bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.s = s
	return f.stopping
}

func (f *followed) isStopping() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopping
}

// stop stops whatever session is there now; replace sees the mark otherwise.
func (f *followed) stop(ctx context.Context) error {
	f.mu.Lock()
	f.stopping = true
	s := f.s
	f.mu.Unlock()
	return s.Stop(ctx)
}

// keeperID names the keeper the session's agent runs behind.
func keeperID(s agent.Session) string {
	if c, ok := s.(agent.Commands); ok {
		return c.KeeperID()
	}
	return ""
}

func (c *Client) relaunch(ctx context.Context, run string) (*proto.Run, error) {
	var r proto.Run
	if err := c.post(ctx, fmt.Sprintf(proto.PathRelaunchFmt, run), struct{}{}, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// answerLoss moves held to the library's note that it continues the session.
// Reopened soon after a loss, the library may write its note about that loss a
// moment after it gave the session out. It is always before the note about the
// retry, and everything of the new agent is after it.
func (f *followed) answerLoss() {
	events, err := f.session().Log().Since(max(f.held, 0))
	if err != nil {
		return
	}
	for i := range events {
		if events[i].Kind == agent.EventRecovered {
			f.held = events[i].Seq
		}
	}
}

// hasEvent looks for an event after seq in the session's log.
func hasEvent(f *followed, seq int64, kind agent.EventKind) bool {
	events, err := f.session().Log().Since(max(seq, 0))
	if err != nil {
		return true // cannot tell: wait for what the agent says
	}
	for i := range events {
		if events[i].Kind == kind {
			return true
		}
	}
	return false
}

func state(h *host.Host, id string) agent.State {
	list := h.List()
	for i := range list {
		if list[i].Spec.ID == id {
			return list[i].State
		}
	}
	return agent.StateFailed
}

func (p *keeperPool) record(id string) (*host.Record, error) {
	reg, err := host.OpenRegistry(filepath.Join(p.data, "keeper-registry"))
	if err != nil {
		return nil, err
	}
	rows, _ := reg.Load() // damaged records of other sessions are reported elsewhere
	for i := range rows {
		if rows[i].Spec.ID == id {
			return &rows[i], nil
		}
	}
	return nil, errors.New("the saved session is gone")
}

// hostedLaunch is the configuration a new agent of the run starts with.
func (l *Loop) hostedLaunch(ctx context.Context, r *proto.Run, id, work string) (client.SessionConfig, error) {
	if r.Pipeline == model.CodexPipeline {
		return client.SessionConfig{}, errors.New("a Codex session cannot be started again")
	}
	if r.InFolder() {
		// Checked again: Docker would create a folder that is gone.
		if now, err := boxFolder(work, l.Cfg); err != nil {
			return client.SessionConfig{}, err
		} else if now != work {
			return client.SessionConfig{}, errors.New("the session's folder is another one now")
		}
	}
	l.stopWarm("run " + r.ID).wait() // a retry comes here without Loop.start
	_, cfg, err := l.hostedConfig(ctx, r, id, work)
	if err == nil {
		err = l.openBox(ctx, &cfg)
	}
	return cfg, err
}
