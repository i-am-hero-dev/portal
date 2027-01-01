package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

// KeeperPublisher belongs to one session delivery loop. The loop supplies
// events in host order, retrying the same event when Publish fails.
type KeeperPublisher struct {
	hub          *Client
	run, session string
	epoch        int64
	commit       func(context.Context, string, int64) error
	confirmed    int64
	posted       int64 // the last event that a request named
	stopped      bool
	marks        []secretmark.Mark // values that never leave this machine
	// usage reads what a Codex session used in all its turns; nil = the agent reports
	// it itself. The event that closes a turn takes what is not in counted yet.
	usage   func(context.Context) (codexTurn, error)
	counted []model.StepModel
	turnUSD float64 // the price of the turn that ended last, 0 = not known
	// goesOn: the event ends a turn that the session continues after a usage
	// limit. What it used is counted once, with the end of the next turn.
	goesOn bool
	// onCounted saves what is counted, see keepCounted.
	onCounted func([]model.StepModel)
	log       *zap.Logger
}

// NewKeeperPublisher binds the stream to the grant that opened its host.
func (c *Client) NewKeeperPublisher(h *host.Host, run *proto.Run, session string) (*KeeperPublisher, error) {
	if h == nil || run == nil || !runIDRe.MatchString(run.ID) || run.LeaseEpoch <= 0 || session == "" {
		return nil, errors.New("invalid keeper stream")
	}
	return &KeeperPublisher{hub: c, run: run.ID, session: session, epoch: run.LeaseEpoch, commit: h.CommitContext}, nil
}

// Publish keeps one event in flight. A lost ACK retries the exact same
// sequence even when more events have appeared on the host in the meantime.
func (p *KeeperPublisher) Publish(ctx context.Context, e *agent.Event) error {
	if e == nil || e.Seq <= 0 {
		return errors.New("missing host event sequence")
	}
	if e.Detached {
		return errors.New("keeper detached before exit")
	}
	return p.send(ctx, e)
}

// PublishAll is Publish for several events in host order, in as few requests as the hub
// takes. A retry passes the same events again.
func (p *KeeperPublisher) PublishAll(ctx context.Context, events []agent.Event) error {
	for i := range events {
		if events[i].Seq <= 0 {
			return errors.New("missing host event sequence")
		}
		if events[i].Detached {
			return errors.New("keeper detached before exit")
		}
	}
	return p.sendAll(ctx, events)
}

// send also takes the note that the connection to the keeper broke. Only a
// retry sends it: by then the session no longer counts as running.
func (p *KeeperPublisher) send(ctx context.Context, e *agent.Event) error {
	return p.sendAll(ctx, []agent.Event{*e})
}

func (p *KeeperPublisher) sendAll(ctx context.Context, events []agent.Event) error {
	for len(events) > 0 && events[0].Seq <= p.confirmed {
		events = events[1:]
	}
	for i := range events {
		if events[i].Seq != p.confirmed+1+int64(i) {
			return fmt.Errorf("keeper event gap after %d: %w", p.confirmed, agent.ErrGap)
		}
	}
	for len(events) > 0 {
		n, err := p.request(ctx, events)
		if err != nil {
			return err
		}
		events = events[n:]
	}
	return nil
}

// request sends as many of the first events as one batch holds and returns how many. The
// end of a turn closes its batch: the hub takes the usage of a turn from the last event.
func (p *KeeperPublisher) request(ctx context.Context, events []agent.Event) (int, error) {
	var batch proto.SessionBatch
	size, usd := 0, 0.0
	for i := range events {
		e := &events[i]
		next := proto.SessionBatch{LastSeq: e.Seq}
		closes := e.Kind == agent.EventTurnEnd || e.Kind == agent.EventExited
		cost := 0.0
		if closes && p.usage != nil && !p.goesOn {
			if used, err := p.usage(ctx); err != nil {
				p.log.Warn("the cost of a Codex turn is unknown", zap.String("run", p.run), zap.Error(err))
			} else {
				used = used.since(p.counted)
				cost, e = used.usd, used.put(&next, e)
			}
		}
		e, err := maskEvent(e, p.marks)
		if err != nil {
			return 0, fmt.Errorf("mask event: %w", err)
		}
		if e, err = fitEvent(next, e); err != nil {
			return 0, err
		}
		next.Events = []agent.Event{*e}
		raw, err := json.Marshal(&next) // counts the envelope once per event: never too small
		if err != nil {
			return 0, fmt.Errorf("measure event: %w", err)
		}
		if i > 0 && size+len(raw) > proto.MaxSessionBatchBytes {
			break
		}
		size, usd = size+len(raw), cost
		next.Events = append(batch.Events, *e)
		batch = next
		if closes || len(batch.Events) == proto.MaxSessionEvents {
			break
		}
	}
	return len(batch.Events), p.deliver(ctx, &batch, events[:len(batch.Events)], usd)
}

// deliver posts one batch, then commits its events in order. sent are the events as the
// host has them; usd is the price of the turn that the last one closes.
func (p *KeeperPublisher) deliver(ctx context.Context, batch *proto.SessionBatch, sent []agent.Event, usd float64) error {
	p.posted = max(p.posted, batch.LastSeq)
	var ack proto.SessionAck
	if err := p.hub.post(proto.WithLeaseEpoch(ctx, p.epoch), fmt.Sprintf(proto.PathSessionEventsFmt, url.PathEscape(p.run)), batch, &ack); err != nil {
		return err
	}
	// The hub may have more, from a longer batch that this publisher could not commit.
	if ack.Confirmed < batch.LastSeq || ack.Confirmed > p.posted {
		return fmt.Errorf("hub confirmed %d for host event %d", ack.Confirmed, batch.LastSeq)
	}
	for i := range sent {
		e := &sent[i]
		if e.Source != nil {
			if err := p.commit(ctx, p.session, e.Seq); err != nil {
				return fmt.Errorf("commit keeper event: %w", err)
			}
		}
		p.confirmed = e.Seq
		switch e.Kind {
		case agent.EventStopped, agent.EventExited:
			p.stopped = true
		case agent.EventStarted:
			p.stopped = false
		}
	}
	p.counted = model.AddModels(p.counted, batch.Usage)
	if len(batch.Usage) > 0 && p.onCounted != nil {
		p.onCounted(p.counted)
	}
	if sent[len(sent)-1].Kind == agent.EventTurnEnd {
		p.turnUSD = usd
	}
	return nil
}

// Finish flushes through the terminal event before the hub closes ingestion.
// The caller freezes the session first. A detached process is still alive.
func (p *KeeperPublisher) Finish(ctx context.Context, log *agent.EventLog, code int, reason string) error {
	events, err := log.Since(p.confirmed)
	if err != nil {
		return err
	}
	if err = p.PublishAll(ctx, events); err != nil {
		return err
	}
	if !p.stopped || p.confirmed != log.Last() {
		return errors.New("keeper stop or exit not confirmed")
	}
	_, err = p.hub.Report(proto.WithLeaseEpoch(ctx, p.epoch), p.run, &proto.Report{KeeperSession: true, SessionID: p.session, State: model.RunExited, ExitCode: &code, Error: trimReason(secretmark.Mask(reason, p.marks))})
	return err
}

// publisher starts after the last event the hub confirmed. The registry
// reserves host sequence blocks across restarts: only the saved start of this
// block can authorize skipping the preceding gap.
func (p *keeperPool) publisher(f *followed) (*KeeperPublisher, error) {
	pub, err := p.hub.NewKeeperPublisher(p.hostOf(f.run), &proto.Run{ID: f.run, LeaseEpoch: f.epoch}, f.id)
	if err != nil {
		return nil, err
	}
	pub.confirmed = max(f.next-1, 0)
	if s, ok := f.session().(*hostedCodex); ok {
		pub.log = p.log
		if s.passes != nil {
			pub.counted = s.passes.Counted
		}
		pub.usage = func(ctx context.Context) (codexTurn, error) {
			return readCodexTurn(ctx, s.sessions, s.ThreadID(), codexUsageWait)
		}
		if s.Session != nil {
			p.keepCounted(pub, s.ThreadID())
		}
	}
	pub.marks, err = p.secretMarks(f.run)
	return pub, err
}
