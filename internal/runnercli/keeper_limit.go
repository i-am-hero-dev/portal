package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/usagelimit"
	"iamhero.dev/pkg/utc"
)

// hostedLimit is a hosted session that met the usage limit of its login. It is
// kept on disk with the session, so a restarted runner goes on waiting.
type hostedLimit struct {
	// Seq and Source are the last event that counted here. After a restart the
	// keeper tells events again: with a new number, but the same source.
	Seq    int64            `json:"seq"`
	Source *agent.Source    `json:"source,omitempty"`
	Waits  usagelimit.Waits `json:"waits"`
	// Until is when the agent goes on; zero = it works again.
	Until time.Time `json:"until,omitzero"`
	Said  string    `json:"said"`
	// Over: no reset is named for a day, there were too many stops, or the agent does
	// not take the message to go on. The session ends.
	Over bool `json:"over,omitempty"`
	// Login is what Claude last said of the login this session uses.
	Login usagelimit.Measured `json:"login,omitzero"`
	// GoOn is the message that goes on with the work, once it may have been sent.
	GoOn *goOnMessage `json:"goOn,omitempty"`
	// Tries counts the messages in a row that did not get through.
	Tries int `json:"tries,omitempty"`

	told bool // the hub knows it
}

// maxGoOn is how often, once a minute, the message to go on is tried.
const maxGoOn = 30

func (h *hostedLimit) waiting() bool { return h != nil && !h.Until.IsZero() && !h.Over }

// had reports whether the event was told before.
func (h *hostedLimit) had(ev *agent.Event) bool {
	if ev.Seq <= h.Seq {
		return true
	}
	return ev.Source != nil && h.Source != nil && ev.Source.Keeper == h.Source.Keeper && ev.Source.Seq <= h.Source.Seq
}

func limitNote(base string) string { return filepath.Join(base, "usage-limit") }

func readLimit(base string) (*hostedLimit, error) {
	raw, err := os.ReadFile(limitNote(base)) //nolint:gosec // a path of the runner's own
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // no limit
	}
	var h hostedLimit
	if err == nil {
		err = json.Unmarshal(raw, &h)
	}
	if err != nil {
		return nil, fmt.Errorf("read the usage limit: %w", err)
	}
	return &h, nil
}

// loadLimit goes on with the wait that an earlier follower of the session left.
func (p *keeperPool) loadLimit(f *followed) (err error) {
	if f.limit, err = readLimit(keeperBase(p.data, f.run)); err == nil && f.limit.waiting() {
		f.slot.lend()
	}
	return err
}

func (p *keeperPool) saveLimit(f *followed) error {
	raw, err := json.Marshal(f.limit)
	if err != nil {
		return fmt.Errorf("encode the usage limit: %w", err)
	}
	if err = os.WriteFile(limitNote(keeperBase(p.data, f.run)), raw, 0o600); err != nil {
		return fmt.Errorf("keep the usage limit: %w", err)
	}
	return nil
}

// noteLimit keeps what the event says about the usage limit, on disk before the
// hub confirms the event: a runner that restarts then does not see it again.
func (p *keeperPool) noteLimit(f *followed, ev *agent.Event) error {
	var before *hostedLimit
	if f.limit != nil {
		old := *f.limit
		before = &old
	}
	err := p.applyLimit(f, ev)
	if err != nil {
		f.limit = before // what is not on disk must not count as noted: it is noted again
	}
	return err
}

func (p *keeperPool) applyLimit(f *followed, ev *agent.Event) error {
	if f.limit != nil && f.limit.had(ev) {
		if ev.Kind == agent.EventTurnEnd && ev.Source != nil && f.limit.Source != nil && *ev.Source == *f.limit.Source {
			f.limit.Seq = ev.Seq // see endedAtLimit
		}
		return nil
	}
	switch ev.Kind {
	case agent.EventAccepted: // the runner's own message, or one of a person
		if !f.limit.waiting() {
			return nil
		}
		f.limit.Until, f.limit.told = time.Time{}, false
		f.slot.take()
		return p.saveLimit(f)
	case agent.EventTurnEnd:
	default:
		return p.noteLogin(f, ev)
	}
	if ev.Turn != nil && !ev.Turn.IsError {
		if f.limit == nil {
			return nil
		}
		f.limit = &hostedLimit{Seq: ev.Seq, Source: ev.Source, told: f.limit.told && !f.limit.waiting()}
		return p.saveLimit(f)
	}
	stop := p.stopOf(f, ev)
	if stop == nil {
		return nil
	}
	h := &hostedLimit{Seq: ev.Seq, Source: ev.Source, Said: stop.Said}
	if f.limit != nil {
		h.Waits, h.Login = f.limit.Waits, f.limit.Login
	}
	until, ok := h.Waits.Next(stop, utc.Now())
	h.Until, h.Over = until, !ok
	if !ok { // the hub has to know the limit all the same
		h.Until = utc.Now().Add(model.LimitRetry)
	}
	f.limit = h
	return p.saveLimit(f)
}

// endedAtLimit: this event ended the turn at the usage limit.
func (f *followed) endedAtLimit(ev *agent.Event) bool {
	return ev.Kind == agent.EventTurnEnd && f.limit != nil && f.limit.Said != "" && f.limit.Seq == ev.Seq
}

// sitsOut reports whether the session goes on after this end of a turn: it met a
// usage limit and waits for the reset. The hub is told of a limit in any case.
func (p *keeperPool) sitsOut(ctx context.Context, f *followed, ev *agent.Event) bool {
	if !f.endedAtLimit(ev) || f.isStopping() {
		return false
	}
	if f.limit.waiting() {
		f.slot.lend()
	}
	p.syncLimit(ctx, f)
	return !f.limit.Over
}

func (f *followed) whyFailed(ev *agent.Event) string {
	if f.endedAtLimit(ev) {
		return "usage limit: " + f.limit.Said
	}
	return "agent turn failed"
}

// syncLimit tells the hub of the wait, or of its end, and goes on with the work
// when the time has come. What fails is tried again at the next look.
func (p *keeperPool) syncLimit(ctx context.Context, f *followed) {
	h := f.limit
	defer func() { f.noteLimit(h) }()
	if h == nil || f.isStopping() {
		return
	}
	if !h.told {
		if err := p.tellLimit(ctx, f); err != nil {
			p.log.Warn("report the usage limit", zap.String("run", f.run), zap.Error(err))
			return
		}
		h.told = true
	}
	if !h.waiting() || utc.Now().Before(h.Until) {
		return
	}
	if !f.slot.tryTake() { // the next free place is its own
		return
	}
	if err := p.goOn(ctx, f); err != nil {
		p.log.Warn("go on after the usage limit", zap.String("run", f.run), zap.Error(err))
		h.Until, h.Tries = utc.Now().Add(time.Minute), h.Tries+1
		f.slot.lend()
		if h.Tries >= maxGoOn {
			h.Over = true
			p.log.Error("the agent does not go on after the usage limit: its session ends", zap.String("run", f.run))
		}
		if err = p.saveLimit(f); err != nil {
			p.log.Warn("keep the usage limit", zap.String("run", f.run), zap.Error(err))
		}
		return
	}
	// The event of the message comes later; until then it is not sent again.
	h.Until, h.told, h.Tries = time.Time{}, false, 0
	if err := p.saveLimit(f); err != nil {
		p.log.Warn("the usage limit is over", zap.String("run", f.run), zap.Error(err))
	}
}

func (p *keeperPool) tellLimit(ctx context.Context, f *followed) error {
	rep := &proto.Report{KeeperSession: true, SessionID: f.id, State: model.RunRunning}
	if !f.limit.Until.IsZero() {
		rep.LimitUntil = &f.limit.Until
	}
	call, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := p.hub.Report(call, f.run, rep)
	return err
}
