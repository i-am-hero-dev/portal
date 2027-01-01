package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/codexrollout"
	"iamhero.dev/internal/usagelimit"
	"iamhero.dev/pkg/utc"
)

// goOnMessage names the message that goes on after a limit. It is on disk before the
// message is sent: after a lost answer or a restart the agent is asked whether it has
// it, and it never gets it twice.
type goOnMessage struct {
	// ID and Keeper name it for a Claude session: its keeper takes an ID once.
	ID     string `json:"id,omitempty"`
	Keeper string `json:"keeper,omitempty"`
	// Turns is how many turns a Codex thread had before it: Codex knows no IDs.
	Turns int `json:"turns,omitempty"`
}

var errNotTaken = errors.New("the agent did not take the message yet")

// goOn sends the message, or finds that the agent has it. An error: try again.
func (p *keeperPool) goOn(ctx context.Context, f *followed) error {
	ctx, cancel := context.WithTimeout(ctx, startFor)
	defer cancel()
	if s, ok := f.session().(*hostedCodex); ok {
		return p.goOnCodex(ctx, f, s)
	}
	h, keeper := f.limit, keeperID(f.session())
	if keeper == "" {
		return errKeeperLost
	}
	if h.GoOn == nil || h.GoOn.Keeper != keeper { // what another agent process got died with it
		h.GoOn = &goOnMessage{ID: newUUID(), Keeper: keeper}
		if err := p.saveLimit(f); err != nil {
			h.GoOn = nil
			return err
		}
	}
	out, err := p.hostOf(f.run).SendCommand(ctx, f.id, agent.Command{ID: h.GoOn.ID, Keeper: keeper, Text: afterLimit})
	switch out.State {
	case agent.Delivered, agent.Accepted:
		return nil
	case agent.FailedCommand: // it is known not to have arrived, and its ID is used
		h.GoOn = nil
	}
	return errors.Join(errNotTaken, err)
}

func (p *keeperPool) goOnCodex(ctx context.Context, f *followed, s *hostedCodex) error {
	h := f.limit
	thread, err := codexThread(s)
	if err != nil {
		return err
	}
	if h.GoOn != nil {
		switch {
		case s.State() == agent.StateBusy, thread.Turns > h.GoOn.Turns && !thread.Over:
			return nil
		case thread.Turns > h.GoOn.Turns:
			s.endedTurn() // it went on, and ended while nobody listened
			return nil
		}
	}
	h.GoOn = &goOnMessage{Turns: thread.Turns}
	if err = p.saveLimit(f); err != nil {
		h.GoOn = nil
		return err
	}
	return p.hostOf(f.run).Send(ctx, f.id, afterLimit)
}

func codexThread(s *hostedCodex) (codexrollout.Thread, error) {
	reader := codexrollout.Reader{Files: codexrollout.Files{Dir: s.sessions}}
	t, err := reader.Thread(s.ThreadID())
	if err != nil {
		return t, fmt.Errorf("read the Codex thread: %w", err)
	}
	return t, nil
}

// noteLogin keeps what Claude says of its login's limits between two turns.
func (p *keeperPool) noteLogin(f *followed, ev *agent.Event) error {
	if ev.Kind != agent.EventOther {
		return nil
	}
	m, ok := usagelimit.FromClaude(ev.Raw)
	if !ok || f.limit == nil && !m.Refused || f.limit != nil && f.limit.Login == m {
		return nil
	}
	if f.limit == nil {
		f.limit = &hostedLimit{told: true} // nothing to tell: it does not wait
	}
	f.limit.Login = m
	return p.saveLimit(f)
}

// stopOf is the usage limit that ended the turn, nil when it failed for another reason.
func (p *keeperPool) stopOf(f *followed, ev *agent.Event) *usagelimit.Stop {
	s, isCodex := f.session().(*hostedCodex)
	said := ev.Err
	if !isCodex && ev.Turn != nil { // Claude says it as its answer. That of Codex is the agent's own text.
		said = ev.Turn.Text
	}
	stop, ok := usagelimit.Detect(said, utc.Now().In(time.Local)) // the program names clock times of this computer's zone
	if !ok {
		return nil
	}
	var login usagelimit.Measured
	if isCodex {
		thread, err := codexThread(s)
		if err != nil {
			p.log.Warn("read the limits of the Codex login", zap.String("run", f.run), zap.Error(err))
		}
		login = usagelimit.Measured{Refused: !thread.UsedUpUntil.IsZero(), ResetAt: thread.UsedUpUntil}
	} else if f.limit != nil {
		login = f.limit.Login
	}
	if !stop.Confirm(login, utc.Now()) {
		return nil
	}
	return stop
}
